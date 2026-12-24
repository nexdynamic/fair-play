# Contributing

Set up and run Fair Play as described in the [README](README.md#develop). Run `make test` and `make check` before you open a pull request.

## Pull requests

Someone who hasn't read the code should be able to tell what your pull request does. Every pull request needs these four sections, which the template sets out:

### What's changed

Describe what people will notice, in plain words. Start with the problem or need, then what happens now. Put implementation details last, and only the ones a reviewer needs.

| Instead of | Write |
| --- | --- |
| Add `heldVibe` to runtime state and restore in `ActionAs` | If something else interrupts a vibe, Start now picks the vibe back up. |
| Each vote quarters rotation weight until the third excludes the track | Each downvote makes a track play less often in mixes and vibes. Three remove it. |

Keep each pull request to one change. If the description needs "also", consider splitting it.

### Screenshots

Show every visible change with an image or a recording:

- Show before and after when you change something that already exists.
- Include a phone-sized view if the layout changes.
- Use a recording for movement, loading states and anything with several steps.
- Use the mock server (`make dev-server`), so no real names, emails or private libraries appear.

If nothing on screen changes, write `No visible change:` and the reason. For example, `No visible change: only affects how backups are written.`

### Release note

Write the lines that should appear in the release notes for this pull request, following the [guidelines below](#release-notes). If there's nothing to tell people, write `None:` and the reason. For example, `None: only changes tests.`

### Testing

Say what you ran, what you tried by hand and what you couldn't check.

The **PR description** check fails if a section is missing or empty, there's no screenshot or reason, or the release note isn't in the right form. Editing the description runs it again.

## Release notes

Release notes are for people who use or run Fair Play, not for people who read its code.

Start each line with one of these:

| Label | Use it for |
| --- | --- |
| `New` | Something people couldn't do before |
| `Improved` | Something that already worked and is now better |
| `Fixed` | Something that was broken |
| `Action needed` | Anything an administrator must do, or that stops working, when they update |

For each line:

- Write one sentence about one change, and say what it means for the reader.
- Use the words people see in the app. Leave out file names, function names and libraries.
- For a fix, describe what went wrong, so people recognise it.
- For `Action needed`, say exactly what to do.

| Instead of | Write |
| --- | --- |
| `Fixed: race in use-volume reconciliation` | `Fixed: The volume slider could jump back after you moved it.` |
| `New: POST /api/downvotes endpoint` | `New: Downvote a track to hear it less often in mixes and vibes.` |
| `Improved: various UI tweaks` | `Improved: Search opens straight from an empty queue.` |

### Putting a release together

1. Collect the release note from each pull request merged since the last release.
2. Group the lines in this order: Action needed, New, Improved, Fixed. Leave out empty groups.
3. Put the changes most people will notice first. Combine lines about the same thing.
4. Add a sentence or two at the top about the most important change, with a screenshot if it's visible.
5. Thank the contributors by GitHub username.
