/** Placeholder for the library home while its first request is in flight. */
export function LibrarySkeleton() {
  const block = "rounded-2xl bg-foreground/[0.08]"

  return (
    <div className="grid gap-8 px-1 py-2">
      <section className="grid gap-4">
        <div className="h-8 w-32 rounded bg-foreground/[0.08]" />
        <div className="grid grid-cols-[repeat(auto-fill,minmax(13rem,1fr))] gap-3.5">
          {Array.from({ length: 6 }, (_, index) => (
            <div key={index} className={`${block} h-40`} />
          ))}
        </div>
      </section>
      <section className="grid gap-4">
        <div className="h-8 w-48 rounded bg-foreground/[0.08]" />
        <div className="flex gap-4 overflow-hidden">
          {Array.from({ length: 5 }, (_, index) => (
            <div key={index} className="grid w-40 shrink-0 gap-2">
              <div className={`${block} aspect-square`} />
              <div className="h-4 w-4/5 rounded bg-foreground/[0.08]" />
              <div className="h-3 w-2/3 rounded bg-foreground/[0.06]" />
            </div>
          ))}
        </div>
      </section>
      <section className="grid gap-4">
        <div className="h-8 w-56 rounded bg-foreground/[0.08]" />
        {Array.from({ length: 5 }, (_, index) => (
          <div key={index} className="flex items-center gap-3 py-1">
            <div className={`${block} size-11 rounded-xl`} />
            <div className="grid flex-1 gap-2">
              <div className="h-4 w-1/3 rounded bg-foreground/[0.08]" />
              <div className="h-3 w-1/4 rounded bg-foreground/[0.06]" />
            </div>
          </div>
        ))}
      </section>
    </div>
  )
}
