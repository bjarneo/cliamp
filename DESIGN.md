---
name: cliamp.stream
description: A website for terminal music player setup and live radio.
colors:
  accent: "#bda6ff"
  peak: "#ffab80"
  live: "#92dfb5"
  bg: "#0a0b17"
  screen: "#10101f"
  panel: "#161627"
  fg: "#f6f5ff"
  secondary: "#ceccdf"
  muted: "#a5a4bc"
  line: "#2c2c40"
  rim: "#474560"
typography:
  display: {fontFamily: "'Schibsted Grotesk Variable', system-ui, sans-serif", fontSize: "clamp(48px, 5.6vw, 83px)", fontWeight: 670, lineHeight: 1.045, letterSpacing: "-0.04em"}
  headline: {fontFamily: "'Schibsted Grotesk Variable', system-ui, sans-serif", fontSize: "clamp(32px, 3.3vw, 48px)", fontWeight: 640, lineHeight: 1.14, letterSpacing: "-0.035em"}
  title: {fontFamily: "'Schibsted Grotesk Variable', system-ui, sans-serif", fontSize: "clamp(22px, 2vw, 30px)", fontWeight: 640, lineHeight: 1.14, letterSpacing: "-0.035em"}
  body: {fontFamily: "'Schibsted Grotesk Variable', system-ui, sans-serif", fontSize: "1rem", fontWeight: 400, lineHeight: 1.6}
  label: {fontFamily: "'Schibsted Grotesk Variable', system-ui, sans-serif", fontSize: "15px", fontWeight: 660, lineHeight: 1.4}
  code: {fontFamily: "'JetBrains Mono', ui-monospace, monospace", fontSize: "0.9em", fontWeight: 500, lineHeight: 1.55}
  command: {fontFamily: "'JetBrains Mono', ui-monospace, monospace", fontSize: "clamp(12px, 1.02vw, 14px)", fontWeight: 500, lineHeight: 1.5}
  terminal: {fontFamily: "'JetBrains Mono', ui-monospace, monospace", fontSize: "clamp(12px, 1vw, 14px)", fontWeight: 500, lineHeight: 1.5}
rounded: {hint: "2px", key: "5px", symbol: "6px", button: "8px", command: "11px", panel: "12px", player: "14px", circle: "50%"}
spacing:
  gutter: "clamp(20px, 6vw, 96px)"
  gutter-narrow: "clamp(18px, 5vw, 42px)"
  section: "clamp(56px, 6vw, 90px)"
  terminal: "clamp(16px, 1.65vw, 24px)"
  row: "26px"
  stack: "32px"
components:
  navigation: {textColor: "{colors.secondary}"}
  install: {backgroundColor: "{colors.accent}", textColor: "{colors.bg}", typography: "{typography.label}", rounded: "{rounded.button}", padding: "11px 20px"}
  command: {backgroundColor: "{colors.screen}", textColor: "{colors.fg}", typography: "{typography.command}", rounded: "{rounded.command}", padding: "8px 9px 8px 19px"}
  filter: {textColor: "{colors.muted}", padding: "13px 0"}
  filter-selected: {textColor: "{colors.accent}"}
  player: {backgroundColor: "{colors.screen}", textColor: "{colors.fg}", typography: "{typography.terminal}", rounded: "{rounded.player}", width: "min(100%, 518px)"}
  station: {height: "{spacing.row}", padding: "0 1ch 0 .5ch"}
  station-current: {textColor: "{colors.accent}"}
  hints: {height: "32px", textColor: "{colors.fg}"}
  hint-key: {backgroundColor: "{colors.panel}", textColor: "{colors.accent}", rounded: "{rounded.hint}", padding: "1px .65ch"}
  hint-key-play: {backgroundColor: "{colors.accent}", textColor: "{colors.bg}"}
  hint-key-play-hover: {backgroundColor: "{colors.fg}"}
  volume: {textColor: "{colors.accent}", height: "{spacing.row}"}
  favorite: {textColor: "{colors.secondary}"}
  favorite-selected: {textColor: "{colors.accent}"}
  badge: {textColor: "{colors.muted}", rounded: "{rounded.key}", padding: "4px 7px 5px"}
  badge-wasm: {textColor: "{colors.accent}"}
---

# Design System: cliamp.stream

## Overview

**Creative North Star: "Midnight broadcast"**

A violet pixel skyline sits behind the install command and a live terminal player. Keyboard hints double as action buttons.

The n8n sponsor link comes immediately below the hero, before the service logos. The radio directory shows station artwork. The player and directory omit per-station listener counts.

**Key Characteristics:**

- A two-line headline with an accented second line.
- One station palette across the page and player.
- A live spectrum, block volume meter and numbered playlist.

## Colors

### Primary

The Lofi station supplies the default lavender accent for links, focus, primary controls and the current station.

### Secondary

The peach peak marks high spectrum levels, the EQ preset and buffering status. The spectrum runs from `#8370fc` through the accent at 36% and `#f193ca` at 65% to the peak.

### Tertiary

Live green marks the active playlist cursor and the `Streaming` status. Omarchy can supply its own green.

### Neutral

Midnight blue supports two lighter surfaces: screen for the player and command, panel for the title bar, menus and code. Use foreground for names, secondary for prose and muted for metadata. Keep gray text at a contrast of 4.5:1 or more with each Omarchy theme. Muted has this contrast on the background and on screen. On panel, use secondary. Use line for dividers and rim for control borders.

**The Station Rule.** Update the accent, peak, playlist position and selected directory row together. Omarchy Theme Sync takes precedence over station colors.

## Typography

Schibsted Grotesk Variable sets the headline, section titles, prose and directory labels. Limit the introduction to `46ch` and general prose to `68ch`.

**The Readout Rule.** Use JetBrains Mono throughout the player and for commands and keys. Align player controls in character units.

## Layout

Center content within `1190px`. The introduction and player take `48%` and `43%` of the width. At `1100px` and below, they take `50%` and `45%`.

Reference sections use `2fr 3fr` columns with an `8%` gap. At `920px` and below, stack these columns with a `32px` gap. Center the introduction above the skyline and player. Move the keyboard hints from below the playlist to above it. The source grid drops from three columns to two, then to one at `620px`.

At `485px` and below, use a `64px` header. Give the skyline section `20px` of top padding and a `114px` row gap. If the viewport height is `770px` or less, reduce those values to `10px` and `92px`.

Subpages use the shared layout for the head, header and footer. Open a subpage with a two-line headline of `clamp(46px, 5vw, 72px)` and the lead in `2fr 3fr` columns. Close it with the skyline above the footer.

## Elevation & Depth

**The Flat List Rule.** Separate directory rows with a `1px` line. Keep the playlist inside the player. Reserve soft shadows for the player, command and mobile menu.

## Shapes

Use small rounded corners for keycaps and square directory artwork. The player has a rounded frame. Its square status indicator becomes a circle during playback.

## Components

- **Navigation:** Keep Install visible when links move into the menu at `840px`. Move the focus to the first link when the menu opens, and close the menu when the focus leaves it. On hover, links take the accent and Install mixes in 20% foreground. Without JavaScript, show the links below the brand.
- **Command:** Make the full row a copy button. Keep the text outside the `button` element, so a visitor without JavaScript can select it. Let long commands wrap. Show a check and `Copied` for `1600ms` after success.
- **Systems:** Name Linux and macOS below the hero command. Link Windows to the release files, because the command does not run in PowerShell.
- **Demo:** Put Watch demo beside the install options. Use the same video dialog for the cover under Get cliamp. Stop live radio when the video starts.
- **Terminal:** Show station, state, genre and elapsed time above the spectrum. Below it, show the stream indicator, EQ, ten-block volume meter, decibels, source and Favorite.
- **Spectrum:** Switch between segmented `ClassicLED` and solid `Bars`. Both use 60 bands from 32 Hz to 16 kHz. Keep the preview static at rest, without audio analysis or under reduced motion.
- **Actions:** Pair each keycap with its action in one button: `Space` Play or Stop, `<` Prev, `>` Next and `v` Visualizer. Fill the Space keycap with the accent. Outside of the player, `Space`, `<` and `>` work only while a station plays. Hide Visualizer at `410px` and below and from `921px` through `1010px`.
- **Playlist:** Show four numbered rows by default and eight on expansion. Mark the current row with a cursor, bold text and a 16% accent tint.
- **Compact player:** At `485px` and below, use a `36px` title bar, `54px` spectrum and three `25px` rows. At heights up to `770px`, use a `42px` spectrum and two rows. Widths up to `355px` also show two rows.
- **Sources:** Underline the selected filter with a `2px` accent line. Directory filters use the same tabs and show a count after each label.
- **Directory row:** Show the name, a format badge, the author with a `22px` round avatar and the description. Put a copy row in `13.5px` JetBrains Mono at the right, or a muted note when no command applies. Below `1000px`, stack the copy row under the text.
- **Badge:** Draw the badge as a small outlined label with the key radius. Tint the Wasm badge with the accent. Other formats stay muted.
- **Disclosures:** Use native details for setup and reference material. The summary shows an `18px` SVG plus when closed and a minus when open.

## Do's and Don'ts

### Do:

- **Do** use a `2px` accent focus outline. Offset it by `4px` normally, `2px` on the meter and `-2px` on playlist rows.
- **Do** keep setup commands and reference links available without JavaScript.

### Don't:

- **Don't** start audio before a user action.
- **Don't** give a button both a name that changes and `aria-pressed`.
- **Don't** animate the spectrum or rotate the globe automatically under reduced motion.
