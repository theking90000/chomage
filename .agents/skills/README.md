# Chomage documentation skills

Write for an operator who knows Kubernetes and is new to Chomage. Use existing
docs as input. Keep a paragraph when it helps the reader choose, act, verify
an outcome or recover from a likely or costly failure.

| Task | Skill |
| --- | --- |
| Clarify who the reader is and what they need | grill-me (uses grilling) |
| Find missing, mixed or misplaced pages | developer-docs-structure-audit |
| Rewrite a page for one purpose | docs-writing |
| Get a first observable result | developer-quickstart-guide |
| Complete one real task | developer-how-to-guide |
| Diagnose an observable failure | developer-troubleshooting-docs |
| Check a public CRD contract | api-reference-quality |
| Identify friction in commands, configuration and errors | dx-audit |
| Read in order without prior product knowledge | cold-reader |

For CRDs, apply the API rubric to the versioned schema and observable behavior.
Cover defaults, omission, valid combinations, update constraints and status
signals where applicable. Verify claims privately against the implementation.
Flag discrepancies with the agreed contract. Keep controller internals out
of operator documentation. Link to the reference for uncommon options.

For a cold read, give a fresh reader the task and the page alone. Record
where they need outside knowledge. The chunker uses uv or Python 3.10+
with markdown-it-py, pysbd and requests. See its SKILL.md for setup.

Each LICENSE.txt records the upstream revision and license. These snapshots
omit upstream evaluation fixtures. The grill-me entry links directly to the
local grilling instructions for Codex. Refresh docs-writing from its pinned
revision as upstream has retired the standalone skill.
