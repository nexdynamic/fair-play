import { ThumbsDownIcon } from "@phosphor-icons/react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { api } from "@/lib/api/endpoints"
import { useIdentity } from "@/providers/identity"

export function DownvoteButton({ trackKey, title }: { trackKey: string; title: string }) {
  const { identity, setJoinOpen } = useIdentity()
  const person = identity && !identity.guest ? identity.id : ""
  const client = useQueryClient()
  const queryKey = ["downvotes", person, trackKey]
  const vote = useMutation({
    scope: { id: queryKey.join(":") },
    mutationFn: (down: boolean) => api.downvote(trackKey, down),
    onMutate: () => client.cancelQueries({ queryKey }),
    onSuccess: data => client.setQueryData(queryKey, data),
    onError: () => {
      toast.error("Couldn’t update your downvote")
      void client.invalidateQueries({ queryKey })
    },
  })
  const state = useQuery({
    queryKey, queryFn: () => api.downvote(trackKey),
    enabled: !!person && !!trackKey && !vote.isPending,
    refetchInterval: 30000, staleTime: 15000,
  })
  const down = vote.isPending ? vote.variables : !!state.data?.down
  const count = (state.data?.count ?? 0) + Number(down) - Number(!!state.data?.down)
  const hint = state.isError && !state.data ? "Couldn’t load votes. Click to retry." : "Play less often in mixes and vibes. Three downvotes remove this track from rotation."
  return (
    <button type="button" disabled={!trackKey || (!!person && state.isLoading)}
      aria-label={`${down ? "Undo downvote for" : "Downvote"} ${title}, ${count} ${count === 1 ? "downvote" : "downvotes"}`}
      aria-pressed={down} title={hint}
      className="-m-2 inline-flex items-center gap-1 rounded-full p-2 text-sm text-muted-foreground tabular-nums transition-colors hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:opacity-50 aria-pressed:text-primary"
      onClick={() => {
        if (!person) return setJoinOpen(true)
        if (!state.data) return void state.refetch()
        vote.mutate(!down)
      }}>
      <ThumbsDownIcon className="size-5" weight={down ? "fill" : "regular"} aria-hidden />
      {count > 0 && count}
    </button>
  )
}
