# Instructions for agents

## Editing video with dalcy

1. Look at raw files first: `dalcy probe <file>...`, `dalcy sheet <file>`.
2. Edit `edit.dalcy.yaml` → `dalcy check --json`. Fix every diagnostic.
3. Preview cheaply before a full render: `dalcy still --at <time>`, `dalcy render --range <A-B> --draft`.
4. `dalcy render --json`. Exit 3 → a verify check failed. NEVER deliver that render. Fix the cause, render again.
5. **After every full render, MUST read `<output>.verify.json` AND open `<output>.sheet.png`.**
   - Report or fix every `warn` check.
   - Compare each still with the requested shot. Passing checks do not show the right shot is on screen.

Add `--json` to read results. Exit codes and commands: `docs/design.md`, "Commands".

Tests live in the private `dalcyhq/dalcy-test` repository. See `docs/testing.md` before running or changing them.
