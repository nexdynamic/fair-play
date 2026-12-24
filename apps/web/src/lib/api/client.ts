/**
 * fetch wrapper with the legacy page's semantics: a timeout per call and the
 * PocketBase token in the Authorization header. A browser still holding the
 * Python server's device token sends it to /api/me once, to exchange it. Errors are classified as network,
 * timeout or http (with the server's message and code).
 */
import { forgetLegacyToken, getLegacyToken, getSessionToken } from "./identity"
import { ResponseShapeError, parseErrorBody } from "./parse"
import { reachability } from "./reachability"

export type ApiErrorKind = "network" | "timeout" | "http"

export class ApiError extends Error {
  readonly kind: ApiErrorKind
  readonly status: number
  readonly code: string
  constructor(message: string, kind: ApiErrorKind, status = 0, code = "") {
    super(message)
    this.name = "ApiError"
    this.kind = kind
    this.status = status
    this.code = code
  }
  get isVolumio(): boolean {
    return this.code.startsWith("volumio")
  }
}

export const isApiError = (value: unknown): value is ApiError => value instanceof ApiError

export interface RequestOptions {
  body?: Record<string, unknown>
  timeout?: number
  signal?: AbortSignal
}

export async function request<T>(path: string, parse: (value: unknown) => T, options: RequestOptions = {}): Promise<T> {
  const { body, timeout = 15000, signal } = options
  signal?.throwIfAborted()
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort("timeout"), timeout)
  const onAbort = () => controller.abort("cancelled")
  signal?.addEventListener("abort", onAbort)
  const session = getSessionToken()
  const headers = new Headers()
  if (session) headers.set("Authorization", session)
  if (body) headers.set("Content-Type", "application/json")
  const legacy = (!session && path === "/api/me") || path === "/api/sign-out" ? getLegacyToken() : ""
  let response: Response
  let data: unknown
  try {
    response = await fetch(path, {
      signal: controller.signal,
      headers,
      ...(body ? { method: "POST", body: JSON.stringify({ ...body, ...(legacy ? { token: legacy } : {}) }) } : {}),
    })
    // Headers can arrive well before the body. Keep both abort paths active.
    try {
      data = await response.json()
    } catch (error) {
      if (controller.signal.aborted || !(error instanceof SyntaxError)) throw error
      data = null
    }
  } catch (error) {
    if (signal?.aborted) throw error // TanStack Query cancelled it; not a failure.
    const timedOut = controller.signal.aborted
    reachability.noteNetworkFailure()
    throw new ApiError(timedOut ? "That took too long. Try again in a moment." : "Can’t reach Fair Play. Check your connection.", timedOut ? "timeout" : "network")
  } finally {
    clearTimeout(timer)
    signal?.removeEventListener("abort", onAbort)
  }
  if (response.status === 204) {
    reachability.noteSuccess()
    return parse(null)
  }
  if (!response.ok || data === null) {
    reachability.noteHttpError()
    const errorBody = parseErrorBody(data)
    const fallback = response.status >= 500 ? "Fair Play hit a problem. Try again in a moment." : "Something went wrong. Try again."
    const code = errorBody?.code || (response.status === 502 ? "volumio_unreachable" : response.status >= 500 ? "server_error" : "bad_request")
    throw new ApiError(errorBody?.error || fallback, "http", response.status, code)
  }
  reachability.noteSuccess()
  if (legacy && path === "/api/me") forgetLegacyToken() // exchanged for a session
  try {
    return parse(data)
  } catch (error) {
    if (error instanceof ResponseShapeError) throw new ApiError(error.message, "http", response.status, "bad_response")
    throw error
  }
}
