import { RecordingConfirmationProvider } from "@/providers/recording-confirmation"
import { PromptHost } from "@/components/ui/prompt-host"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { LazyMotion } from "motion/react"
import { StrictMode, Suspense, lazy } from "react"
import { createRoot } from "react-dom/client"

import "vaul-styles.css"
import "./index.css"
import App from "./App.tsx"
import { AppUpdate } from "@/components/shell/AppUpdate"
import { SetupGate, authPage } from "@/components/auth/AuthPages"
import { appAssetSignature } from "@/lib/app-assets"
import { OverlayScrollbar } from "@/components/ui/overlay-scrollbar"
import { Toaster } from "@/components/ui/sonner"
import { TooltipProvider } from "@/components/ui/tooltip"
import { registerThemeProperties } from "@/lib/theme/apply"
import { IdentityProvider } from "@/providers/identity"
import { SettingsProvider } from "@/providers/settings"

registerThemeProperties()

const loadMotionFeatures = () => import("@/lib/motion-features").then((module) => module.default)

const queryClient = new QueryClient({
  defaultOptions: {
    queries: { refetchOnWindowFocus: true, staleTime: 0 },
    mutations: { retry: false },
  },
})

// Development only: the design-system showcase. Tree-shaken from production builds.
const Showcase = import.meta.env.DEV ? lazy(() => import("./showcase/Showcase.tsx")) : null
const showShowcase = Showcase !== null && window.location.pathname === "/design-system"

// Invitations, password resets, email verification and setup have pages of their own.
const page = authPage(window.location.pathname)

const root = document.getElementById("root")
if (!root) throw new Error("Missing #root")
const loadedAssets = import.meta.env.PROD ? appAssetSignature(document) : null

createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <SettingsProvider>
       <LazyMotion features={loadMotionFeatures} strict>
        <TooltipProvider>
          <IdentityProvider>
            <RecordingConfirmationProvider>
            {showShowcase && Showcase ? (
              <Suspense fallback={null}><Showcase /></Suspense>
            ) : page ?? (
              <SetupGate><App /></SetupGate>
            )}
            </RecordingConfirmationProvider>
            <PromptHost />
            <Toaster position="bottom-center" />
            <OverlayScrollbar />
            <AppUpdate loadedAssets={loadedAssets} />
          </IdentityProvider>
        </TooltipProvider>
       </LazyMotion>
      </SettingsProvider>
    </QueryClientProvider>
  </StrictMode>,
)
