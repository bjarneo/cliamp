# cliamp.stream

Astro builds the website as static files. Use Node.js 24 and npm.

1. From the repository root, install the dependencies with `npm ci --prefix site`.
2. To edit the site, run `npm run dev --prefix site`.
3. To export the static site, run `npm run build --prefix site`.
4. To preview the export, run `npm run preview --prefix site`.

Publish the contents of `site/dist/`. The Pages workflow builds this directory for each release. Astro copies `site/public/install.sh` to `/install.sh`.

The page starts at `site/src/pages/index.astro`. Edit the sections in `site/src/components/` and the station list in `site/src/data/stations.ts`. The browser requests live counts and audio from `radio.cliamp.stream`.

The demo uses `site/public/cliamp-after-dark.mp4` and `site/public/cliamp-after-dark.vtt`. The browser loads the video on request. Update the cover in `site/src/assets/cliamp-cover.webp` when you replace the video.
