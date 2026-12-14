---
version: 1
slug: "site-src-pages-community-plugins-astro"
primary_target: "site/src/pages/community-plugins.astro"
related_targets: ["site/src/data/community.ts","site/src/layouts/Layout.astro"]
---

# Community plugins

Mode: Operate. A visitor finds a plugin, sees if it loads in cliamp 3 and copies its install command. Plugin authors learn how to join the list. Keep the list, the commands and the links readable without JavaScript.

Facts: `site/src/data/community.ts` holds the entries in the order the community added them. `format` is `wasm`, `lua` or `herdr`. The page derives each install command from the repository URL. On 2026-12-14, 3 entries were Wasm, 16 were Lua and 1 was a herdr plugin. The official group lists the 12 `cliamp/provider-<id>` repositories and Skull.

Decisions from the maintainer: the route is `/community-plugins/`. Show one list in data order with a badge on each entry. Only Wasm entries show an install command. Lua and herdr entries show a short note. List the official plugins too, below the community list.

The command rows use 13.5px JetBrains Mono, the size of the command rows in Get cliamp, not the larger hero command.

## Direction contract

THESIS: The directory reads like a terminal listing. One flat list in the order the community added each plugin. Each row says if the plugin loads in cliamp 3 and gives the exact command. It refuses a grid of same-size icon cards.

OWN-WORLD: Midnight broadcast from DESIGN.md. A midnight ground, the lavender accent, rows that a 1px line separates, JetBrains Mono copy rows as in Get cliamp, the two-line headline with an accented second line, and the pixel skyline as the close.

STORY: A cliamp 3 user picks Wasm in the filter, copies a command and installs. A cliamp 2.5 user sees which plugins are Lua. An author reads how to add a plugin. The official plugins follow as a compact second list.

FIRST VIEWPORT: The shared header. On the left, "Community plugins" on two lines near 72px, the accent on the second line, and one lead paragraph. On the right, the counts, the risk note and the author links. Below, the filter tabs with counts and the first rows of the list.

FORM: An extension of the established Midnight broadcast world. The request named the structure, so no concept roll ran and there is no seed key. Code first.

FINISH: unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance
