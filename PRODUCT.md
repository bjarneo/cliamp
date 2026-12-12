# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

Terminal users on Linux, macOS and Windows want to install cliamp and hear it play. Plugin authors and script authors also use the reference links.

## Product Purpose

Help visitors install cliamp. Let them try cliamp radio in the browser and find the setup guide for their music source.

## Positioning

cliamp puts local files, music services, media servers, podcasts and radio in one keyboard-controlled terminal player. It supports visualizers, an equalizer, lyrics and Wasm plugins.

## Operating Context

Visitors copy a command into a terminal or download a release. The web demo plays live radio after a user action.

## Capabilities and Constraints

Astro exports static files for GitHub Pages. Keep the public installer URL, existing section links, radio controls, listener map, desktop theme support and sponsor link.

## Evidence on Hand

Use `README.md` for install commands and `docs/` for player behavior. The radio service supplies live audio and listener counts. Go tests compare the site with the player.

## Product Principles

- Put the install command within reach on the first screen.
- Let visitors hear a real station before they install.
- Keep setup instructions and reference links available without JavaScript.
