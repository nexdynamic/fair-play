import assert from "node:assert/strict"
import { readFileSync } from "node:fs"
import { test } from "node:test"
import { problems } from "./check-pr.mjs"

const good = {
  "What's changed": "If something else interrupts a vibe, Start now picks the vibe back up.",
  Screenshots: "![After](https://example.test/after.png)",
  "Release note": "- Fixed: Start did nothing after a vibe was interrupted.\n- New: Search from an empty queue.",
  Testing: "make test",
}
const body = (changes = {}) => Object.entries({ ...good, ...changes }).map(([name, text]) => `## ${name}\n\n${text}\n`).join("\n")
const failing = (changes) => problems(body(changes)).map((problem) => problem.split(":")[0])

test("accepts a complete description", () => {
  assert.deepEqual(problems(body()), [])
  assert.deepEqual(problems(body().replaceAll("\n", "\r\n").replace("What's", "What’s")), [])
})

test("accepts reasons in place of screenshots and a release note", () => {
  assert.deepEqual(failing({ Screenshots: "No visible change: only affects backups.", "Release note": "None: only changes tests." }), [])
})

test("accepts uploaded images and recordings", () => {
  for (const Screenshots of ['<img width="400" src="https://example.test/a.png">', "https://github.com/user-attachments/assets/abc-123"]) {
    assert.deepEqual(failing({ Screenshots }), [])
  }
})

test("rejects an empty description and the untouched template", () => {
  const template = readFileSync(new URL("../pull_request_template.md", import.meta.url), "utf8")
  for (const empty of [null, "", "Adds downvotes.", template]) assert.equal(problems(empty).length, 4)
})

test("rejects a missing screenshot, or no reason for it", () => {
  for (const Screenshots of ["", "Looks good", "No visible change", "No visible change:"]) {
    assert.deepEqual(failing({ Screenshots }), ["Screenshots"])
  }
})

test("rejects release notes in the wrong form", () => {
  for (const note of ["", "None", "Downvotes", "- Changed: Some things moved.", "- New: Downvote a track.\nand more", "- Fixed:"]) {
    assert.deepEqual(failing({ "Release note": note }), ["Release note"])
  }
})
