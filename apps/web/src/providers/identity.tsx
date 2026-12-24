/**
 * Who is choosing. Holds you (a guest or a signed-in person), the
 * "who's choosing?" flow (an action that needs someone opens the join dialog
 * and runs once they have joined), Google and password sign-in and sign-out, and which of
 * the shared panels is open.
 */
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import { toast } from "sonner"
import { api } from "@/lib/api/endpoints"
import { auth } from "@/lib/api/auth"
import { isApiError } from "@/lib/api/client"
import { forgetIdentity, loadIdentity, saveIdentity, saveSessionToken } from "@/lib/api/identity"
import { parseSignIn } from "@/lib/api/parse"
import type { Identity } from "@/lib/api/types"
import { keys } from "@/hooks/use-server"
import { leaveFor } from "@/lib/navigate"

export type Panel = "profile" | "settings" | "admin" | "library" | "search" | "records" | "like-sign-in"

interface IdentityContextValue {
  identity: Identity | null
  joinOpen: boolean
  setJoinOpen: (open: boolean) => void
  /** Join as a guest, or change your display name. */
  join: (name: string) => Promise<Identity>
  joining: boolean
  /** Leave for Google's account chooser; returns here signed in, with the invitation applied. */
  signIn: (invitation?: string) => Promise<void>
  /** Sign in with an email and password. */
  signInWithPassword: (email: string, password: string) => Promise<Identity>
  /** Take on a profile the server just signed in (registration, invitations, setup). */
  adopt: (identity: Identity) => Promise<void>
  signingIn: boolean
  signOut: () => Promise<void>
  /** Run `action` now if someone has joined; otherwise ask who's choosing and run it after. */
  withName: (action: () => void) => boolean
  panel: Panel | null
  setPanel: (panel: Panel | null) => void
}

const IdentityContext = createContext<IdentityContextValue | null>(null)

/** What came back from Google, in `?sign-in=` (only set when it didn't work). */
const SIGN_IN_PROBLEMS: Record<string, string> = {
  domain: "That account can’t sign in here.",
  unverified: "That account isn’t verified.",
  method_off: "Google sign-in is switched off.",
  invitation_required: "You need an invitation to join.",
  registration_closed: "New accounts aren’t being made.",
  suspended: "This account is suspended.",
  invitation_email: "This invitation is for a different email address.",
  invitation_expired: "This invitation has expired.",
  invitation_revoked: "This invitation was withdrawn.",
  invitation_used: "This invitation has already been used.",
  invitation_invalid: "This invitation link isn’t valid.",
  expired: "Sign-in took too long. Try again.",
  failed: "Couldn’t sign you in. Try again.",
}

function takeSignInResult(): string {
  const url = new URL(window.location.href)
  const result = url.searchParams.get("sign-in")
  if (result === null) return ""
  url.searchParams.delete("sign-in")
  window.history.replaceState(window.history.state, "", url.pathname + url.search + url.hash)
  return result
}

const GOOGLE_CALLBACK = "/auth/google/callback"
const GOOGLE_FLOW_KEY = "fair-play-google-flow"
let callback: Promise<string> | undefined

function finishSignIn(): Promise<string> {
  if (callback) return callback
  const url = new URL(window.location.href)
  if (url.pathname !== GOOGLE_CALLBACK) return Promise.resolve(takeSignInResult())
  window.history.replaceState(window.history.state, "", "/")
  // Strict Mode can run the effect twice. Both runs wait for the same exchange.
  callback = exchangeGoogleCode(url).finally(() => { callback = undefined })
  return callback
}

async function exchangeGoogleCode(url: URL): Promise<string> {
  try {
    const saved = sessionStorage.getItem(GOOGLE_FLOW_KEY)
    sessionStorage.removeItem(GOOGLE_FLOW_KEY)
    if (!saved) return "expired"
    const parsed: unknown = JSON.parse(saved)
    const flow = parseSignIn(parsed)
    const invitation = typeof parsed === "object" && parsed !== null && "invitation" in parsed && typeof parsed.invitation === "string" ? parsed.invitation : ""
    const code = url.searchParams.get("code")
    if (!flow.state || flow.state !== url.searchParams.get("state") || !code) return "failed"
    const token = await api.exchangeGoogleCode(code, flow.codeVerifier, flow.redirectURL, invitation)
    saveSessionToken(token)
    return ""
  } catch (error) {
    return isApiError(error) && error.code in SIGN_IN_PROBLEMS ? error.code : "failed"
  }
}

export function IdentityProvider({ children, initial = loadIdentity() }: { children: ReactNode; initial?: Identity | null }) {
  const [identity, setIdentityState] = useState<Identity | null>(initial)
  const [joinOpen, setJoinOpenState] = useState(false)
  const [panel, setPanel] = useState<Panel | null>(null)
  const [signingIn, setSigningIn] = useState(false)
  const pending = useRef<(() => void) | null>(null)
  const client = useQueryClient()
  const mutation = useMutation({ mutationFn: (name: string) => api.join(name) })
  const { mutateAsync } = mutation

  const setIdentity = useCallback((next: Identity) => {
    setIdentityState(next)
    saveIdentity(next)
  }, [])

  // Confirm who this browser is on load. A remembered guest the server no longer
  // knows (a fresh database) rejoins under the same name, as the legacy page did.
  const remembered = useRef(initial)
  useEffect(() => {
    const controller = new AbortController()
    void (async () => {
      const result = await finishSignIn()
      if (controller.signal.aborted) return
      const problem = SIGN_IN_PROBLEMS[result]
      if (problem) toast(problem)
      try {
        const fresh = await api.me(controller.signal)
        if (!controller.signal.aborted) setIdentity(fresh)
      } catch (error) {
        if (controller.signal.aborted || !isApiError(error) || error.status !== 400) return
        const known = remembered.current
        forgetIdentity()
        setIdentityState(null)
        if (known?.guest) {
          try {
            const fresh = await mutateAsync(known.name)
            if (!controller.signal.aborted) setIdentity(fresh)
          } catch {
            // The next action will ask the guest to join again.
          }
        }
      }
    })()
    return () => controller.abort()
  }, [mutateAsync, setIdentity])

  const setJoinOpen = useCallback((open: boolean) => {
    if (!open) pending.current = null
    setJoinOpenState(open)
  }, [])

  const join = useCallback(async (name: string) => {
    const fresh = await mutateAsync(name)
    setIdentity(fresh)
    setJoinOpenState(false)
    await client.invalidateQueries({ queryKey: keys.queue })
    const next = pending.current
    pending.current = null
    next?.()
    return fresh
  }, [client, mutateAsync, setIdentity])

  const signIn = useCallback(async (invitation?: string) => {
    setSigningIn(true)
    try {
      const flow = await api.signIn()
      if (flow.state) sessionStorage.setItem(GOOGLE_FLOW_KEY, JSON.stringify({ ...flow, ...(invitation ? { invitation } : {}) }))
      leaveFor(flow.url)
    } catch (error) {
      setSigningIn(false)
      toast(error instanceof Error ? error.message : "Couldn’t sign you in. Try again.")
    }
  }, [])

  const adopt = useCallback(async (fresh: Identity) => {
    setIdentity(fresh)
    setJoinOpenState(false)
    await client.invalidateQueries({ queryKey: keys.queue })
    const next = pending.current
    pending.current = null
    next?.()
  }, [client, setIdentity])

  const signInWithPassword = useCallback(async (email: string, password: string) => {
    await auth.signInWithPassword(email, password)
    const fresh = await api.me()
    await adopt(fresh)
    return fresh
  }, [adopt])

  const signOut = useCallback(async () => {
    try {
      await api.signOut()
    } catch (error) {
      toast(error instanceof Error ? error.message : "Couldn’t sign you out. Try again.")
      return
    }
    forgetIdentity()
    setIdentityState(null)
    setPanel(null)
    await client.invalidateQueries({ queryKey: keys.queue })
  }, [client])

  const withName = useCallback((action: () => void) => {
    if (identity) {
      action()
      return true
    }
    pending.current = action
    setJoinOpenState(true)
    return false
  }, [identity])

  const value = useMemo(
    () => ({ identity, joinOpen, setJoinOpen, join, joining: mutation.isPending, signIn, signInWithPassword, adopt, signingIn, signOut, withName, panel, setPanel }),
    [identity, joinOpen, setJoinOpen, join, mutation.isPending, signIn, signInWithPassword, adopt, signingIn, signOut, withName, panel],
  )
  return <IdentityContext.Provider value={value}>{children}</IdentityContext.Provider>
}

export function useIdentity(): IdentityContextValue {
  const value = useContext(IdentityContext)
  if (!value) throw new Error("useIdentity must be used inside IdentityProvider")
  return value
}
