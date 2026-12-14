# cliamp.stream

Astro builds the website as static files. Use Node.js 24 and npm.

1. From the repository root, install the dependencies with `npm ci --prefix site`.
2. To edit the site, run `npm run dev --prefix site`.
3. To export the static site, run `npm run build --prefix site`.
4. To preview the export, run `npm run preview --prefix site`.

Publish the contents of `site/dist/`. The Pages workflow builds this directory for each release. Astro copies `site/public/install.sh` to `/install.sh`.

The page starts at `site/src/pages/index.astro`. Edit the sections in `site/src/components/` and the station list in `site/src/data/stations.ts`. The browser requests live counts and audio from `radio.cliamp.stream`.

The browser loads `site/public/cliamp-v3.0.0.mp4` on request. English captions are in `site/public/cliamp-v3.0.0.vtt`.
When you replace the demo, update `site/src/data/promo.ts`, `site/src/components/Promo.astro` and the root `README.md`.
The site and the README share the cover in `site/src/assets/cliamp-cover.webp`.
