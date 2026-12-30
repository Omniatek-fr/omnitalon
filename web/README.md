# Interface

React, TypeScript and Vite. The Go server embeds the result; nothing here talks to the outside.

| Command | What it does |
|---|---|
| `npm run dev` | the interface against a pretended program (`mock/`), no Go needed. `/?scenario=<name>` opens a given state; the names are in `mock/scenarios.mjs`. Without one, a whole trial plays in about a minute |
| `npm run build` | types, `dist/`, then the copy to `internal/server/dist` and the license texts of its parts to `licenses/` (neither is committed) |
| `npm run mock` | the built interface with the headers of the real server |
| `npm test` | texts, formats and rules of the screens |
| `npm run shots` | after a build: every screen in both languages, both themes and three sizes, in `shots/`. Fails on a console error, an outside request, a horizontal scroll or a raw key. `--quick`, `--only=plan,answer` |

- `src/api.ts` mirrors `internal/api/api.go`.
- Texts: `src/i18n/fr.json` and `en.json`, same keys. A key used with a count has a `_one` and a `_other` form. A fault is `fault.<code>`, `fault.<code>.<why>` for one of its reasons (`why` or `reason` in its values), `fault.<code>.with` when the sentence needs its values; `out.<code>` is the short form beside a model.
- `src/store.ts` holds the state of the trial: the event stream when it is open, a reading every 3 seconds otherwise, every 30 in a hidden tab.
- Colours and rules of the charts: `src/theme.css`. A model keeps its hue on a PC; a state always has a sign and a word.
- The policy of the server refuses inline styles and `data:` addresses. React sets styles through the DOM, which it allows; no HTML string may hold a `style`.
