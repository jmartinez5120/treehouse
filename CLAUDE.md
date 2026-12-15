# treehouse

This repo is building **Treehouse** (command `th`), a TUI for managing AI coding agents across git worktrees.
It was called One Tree (`onet`) and, before that, deckhand; old names are still read for migration.

- The product spec is `design/HANDOFF.md`. Read it before designing or writing code.
- Screen mockups are `design/*.dc.html` (HTML at 1440×900). Use them for exact text,
  layout, glyphs, colors and keybindings. `{{...}}`, `<sc-if>` and `<sc-for>` are design-tool
  template syntax, not something to implement. All data in them is sample data.
- Every color must come from the theme tokens in HANDOFF.md section 5; never hard-code colors.
- Status is never shown by color alone: always pair it with a glyph.
- The language and TUI framework are not chosen yet (HANDOFF.md section 6). Propose
  one with reasons before scaffolding.
