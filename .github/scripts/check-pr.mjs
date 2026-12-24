// Checks a pull request's description against CONTRIBUTING.md.
import { readFileSync } from "node:fs"
import { pathToFileURL } from "node:url"

const LABELS = ["New", "Improved", "Fixed", "Action needed"]
const IMAGE = /!\[[^\]]*\]\([^)\s]+[^)]*\)|<(img|video)\b[^>]*\bsrc=|https:\/\/github\.com\/user-attachments\/assets\/\S+/i

/** The text under each "## " heading, without comments. */
function sections(body) {
  const found = new Map()
  let current = null
  for (const line of body.replace(/\r/g, "").replace(/<!--[\s\S]*?(-->|$)/g, "").split("\n")) {
    const heading = /^##\s+(.+?)\s*#*$/.exec(line)
    if (heading) {
      current = heading[1].toLowerCase().replace(/’/g, "'")
      found.set(current, "")
    } else if (current !== null) {
      found.set(current, found.get(current) + line + "\n")
    }
  }
  return found
}

/** Whether text is `label:` followed by a reason. */
const gives = (label, text) => new RegExp(`^${label}:\\s*\\S+\\s+\\S+`, "im").test(text)

/** What's wrong with a description; empty when nothing is. */
export function problems(body) {
  const found = sections(body ?? "")
  const text = (name) => (found.get(name) ?? "").trim()
  const out = []

  if (text("what's changed").split(/\s+/).filter(Boolean).length < 8) {
    out.push("What's changed: describe in plain words what people will notice.")
  }
  if (!IMAGE.test(text("screenshots")) && !gives("No visible change", text("screenshots"))) {
    out.push('Screenshots: add an image or recording, or write "No visible change:" and the reason.')
  }
  const note = text("release note")
  if (!gives("None", note)) {
    const lines = note.split("\n").filter((line) => line.trim())
    const valid = new RegExp(`^\\s*[-*]\\s+(\\*\\*)?(${LABELS.join("|")}):(\\*\\*)?\\s+\\S+\\s+\\S+`)
    if (!lines.length || !lines.every((line) => valid.test(line))) {
      out.push(`Release note: start each line with "- " and one of ${LABELS.join(", ")}, then a colon. Or write "None:" and the reason.`)
    }
  }
  if (!text("testing")) out.push("Testing: say what you ran and tried.")
  return out
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const event = JSON.parse(readFileSync(process.env.GITHUB_EVENT_PATH, "utf8"))
  const found = problems(event.pull_request.body)
  for (const problem of found) console.log(`::error title=PR description::${problem}`)
  if (found.length) {
    console.log("See CONTRIBUTING.md. Editing the description runs this check again.")
    process.exit(1)
  }
  console.log("The description has everything it needs.")
}
