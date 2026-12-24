import { cn } from "cn"

function Skeleton({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="skeleton"
      className={cn("animate-pulse rounded-xl bg-muted", className)}
      {...props}
    />
  )
}

export { Skeleton }

type SkeletonRevealProps = {
  pending: boolean
  label: string
  skeleton: React.ReactNode
  children: React.ReactNode
}

/** Keep both layers mounted so the shared pulse can cross-fade into the content. */
export function SkeletonReveal({ pending, label, skeleton, children }: SkeletonRevealProps) {
  return (
    <div className={cn("t-skel", !pending && "is-revealed")}>
      <div
        className={cn("t-skel-skeleton pointer-events-none z-10", pending ? "is-pulsing" : "absolute inset-0 overflow-clip")}
        role={pending ? "status" : undefined}
        aria-label={pending ? label : undefined}
        aria-hidden={!pending}
      >
        {skeleton}
      </div>
      <div className="t-skel-content">{pending ? null : children}</div>
    </div>
  )
}
