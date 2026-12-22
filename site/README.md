# cliamp.stream

Astro builds the website as static files. Use Node.js 24 and npm.

1. From the repository root, install the dependencies with `npm ci --prefix site`.
2. To edit the site, run `npm run dev --prefix site`.
3. To export the static site, run `npm run build --prefix site`.
4. To preview the export, run `npm run preview --prefix site`.

Publish the contents of `site/dist/`. The Pages workflow builds this directory for each release. Astro copies `site/public/install.sh` to `/install.sh`.

The home page starts at `site/src/pages/index.astro`. Edit the sections in `site/src/components/` and the station list in `site/src/data/stations.ts`. The browser requests live counts and audio from `radio.cliamp.stream`. It keeps the favorite stations of the visitor in `localStorage`.

The preview image `site/public/og-image.png` shows the top of the home page at 1440 x 756 px, scaled to 1200 x 630 px. When the text of the hero changes, make this image again.

`site/src/pages/community-plugins.astro` serves `/community-plugins/` from the list in `site/src/data/community.ts`. Keep that list in step with `docs/community-plugins.md`. `TestSiteCommunityPlugins` compares the two. All pages use the head, the header and the footer of `site/src/layouts/Layout.astro`. Add each new page to `site/public/sitemap.xml`.

GitHub Pages serves `site/src/pages/404.astro` for each wrong address. This page has no structured data, so the layout asks search engines not to list it. Keep it out of the sitemap.

The atlas of the listener globe has no shape for places such as Singapore. The globe draws a point at their position in `site/src/data/places.json`. `TestSitePlaces` compares that file with `internal/worldmap`.

The browser loads `site/public/cliamp-v3.0.0.mp4` on request. English captions are in `site/public/cliamp-v3.0.0.vtt`.
The source archives of GitHub do not contain the video, so build the site from a clone.
When you replace the demo, update `site/src/data/promo.ts`, `site/src/components/Promo.astro` and the root `README.md`.
The site and the README share the cover in `site/src/assets/cliamp-cover.webp`.
