# chatvault web demo

A static, in-browser copy of the chatvault TUI, built on the synthetic demo
vault (`chatvault demo`). It has no build step, no dependencies and no network
requests besides `data.json`. Everything runs client-side, and edits (aliases,
scope, cleanup) live only in memory.

| File         | What it is                                                     |
| ------------ | -------------------------------------------------------------- |
| `index.html` | Page shell: header with `brew install` copy pill, GitHub link  |
| `style.css`  | TUI palette from `internal/tui/kit/theme.go`, dark and light   |
| `app.js`     | The seven screens, tour, key guide, English/Chinese text       |
| `data.json`  | Generated: both demo vaults (`en`, `zh`) exported as JSON      |

## Regenerate `data.json`

`data.json` is generated from `internal/demo` and must not be edited by hand.
After changing the demo data or the exporter, run this from the repo root:

```sh
go run ./cmd/demo-export -o web-demo/data.json
```

The output is deterministic, so it does not change between runs, machines or
time zones. `go test ./internal/demo` fails when `data.json` is stale. The
same test also enforces the size budget: under 50 KB gzipped in total for
`index.html`, `style.css`, `app.js` and `data.json`. To measure by hand:

```sh
cd web-demo && for f in index.html style.css app.js data.json; do
  printf '%-10s %6d\n' "$f" "$(gzip -9c "$f" | wc -c)"; done |
  awk '{print; t += $2} END {printf "%-10s %6d\n", "total", t}'
```

## Run locally

The page fetches `data.json`, so it must be served over HTTP; opening
`index.html` from `file://` will not work. Any static server will do:

```sh
python3 -m http.server -d web-demo 8000   # then open http://localhost:8000/
```

## Deploy

The folder is the whole site. Publish the four files as they are.

- **GitHub Pages**: copy `web-demo/` to the published branch or folder, or
  upload it with `actions/upload-pages-artifact`. No build step is needed.
- **Cloudflare Pages**: create a project with no build command and set the
  output directory to `web-demo`, or run
  `wrangler pages deploy web-demo`.

All paths are relative, so the demo also works under a sub-path such as
`/projects/chatvault/demo/`.

## Embed

```html
<iframe src="https://example.com/chatvault-demo/?embed=1&tour=0"
        title="chatvault demo" loading="lazy"
        style="width:100%;height:640px;border:0;border-radius:10px"></iframe>
```

Query parameters:

| Parameter | Values          | Default                                     |
| --------- | --------------- | ------------------------------------------- |
| `lang`    | `en`, `zh`      | from the browser language                   |
| `theme`   | `dark`, `light` | from `prefers-color-scheme`                 |
| `tour`    | `1`, `0`        | `1`: the guided tour opens on load          |
| `embed`   | `1`             | off. On: no header, footer or page padding  |

In embed mode the page does not take keyboard focus on load. Keys work after
the visitor clicks into the terminal.

## Keys

| Key           | Action                                                                    |
| ------------- | ------------------------------------------------------------------------- |
| `1`–`7`       | Curate, Chats, Contacts, Media, Search, Sources, Storage                  |
| `ctrl+k`      | Search messages                                                           |
| `L`           | Switch English / 中文                                                      |
| `I`           | Quiet or detailed hints                                                   |
| `T`, `.`, `,` | Start or end the tour, next stop, previous stop                           |
| `?`           | Keyboard guide with the keys for the current screen                       |

On Curate, `space` (or clicking the selected row) turns a chat on or off in one
step, `←`/`→` (or `[`/`]`) pick a category (chat kind), and `u` switches between
all chats and only the ones that sync. `m` switches the current category between
all chats and only the ones turned on, `P` cycles the three presets (`manual` /
`direct all` / `all chats`), and `A` (or clicking an account pill) switches the
account. `ctrl+a` picks every listed chat for batch `i`/`x`/`c`; `tab` focuses
the Details pane; `a`, `f`, `t` and `N` edit alias, folder, tags and note.
Catalog-only chats (in the chat list, never synced) appear only on Curate. On
Chats, `V` shows or hides paused chats.

Every key also has a clickable chip, so the demo works on touch screens.
Viewports narrower than 860px show one pane at a time, switching between the
list and its detail.
