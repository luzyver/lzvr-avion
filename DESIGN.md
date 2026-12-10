---
name: Avion
description: A warm paper and forest ink workspace for mail and administration
colors:
  action: "#215643"
  action-hover: "#164231"
  blue: "#276047"
  red: "#aa3b33"
  ground: "#f7f8f3"
  surface: "#fff"
  rail: "#eff2eb"
  ink: "#1f3029"
  ink-2: "#516057"
  off: "#626d65"
  line: "#ced6cd"
  line-soft: "#e1e6de"
  selected: "#e4efe5"
  danger-line: "#e2c3bd"
typography:
  display:
    fontFamily: "Libre Franklin Variable, system-ui, sans-serif"
    fontSize: "clamp(34px, 4vw, 50px)"
    fontWeight: 650
    lineHeight: 1.08
    letterSpacing: "-.035em"
  headline:
    fontFamily: "Libre Franklin Variable, system-ui, sans-serif"
    fontSize: "clamp(30px, 3.2vw, 44px)"
    fontWeight: 650
    lineHeight: 1.1
    letterSpacing: "-.035em"
  title:
    fontFamily: "Libre Franklin Variable, system-ui, sans-serif"
    fontSize: "18px"
    fontWeight: 700
    lineHeight: 1.45
  body:
    fontFamily: "Libre Franklin Variable, system-ui, sans-serif"
    fontSize: "14px"
    lineHeight: 1.45
  label:
    fontFamily: "Libre Franklin Variable, system-ui, sans-serif"
    fontSize: "13px"
    fontWeight: 600
    lineHeight: 1.45
rounded:
  nav: "6px"
  control: "7px"
  panel: "12px"
  photo: "14px"
spacing:
  control: "8px"
  inset: "12px"
  form: "14px"
  column: "20px"
components:
  button-primary:
    backgroundColor: "{colors.action}"
    textColor: "{colors.surface}"
    rounded: "{rounded.control}"
    padding: "8px 14px"
  button-primary-hover:
    backgroundColor: "{colors.action-hover}"
  button-secondary:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    rounded: "{rounded.control}"
    padding: "8px 14px"
  button-danger:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.red}"
    rounded: "{rounded.control}"
    padding: "8px 14px"
  field-input:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    rounded: "{rounded.control}"
    padding: "8px 12px"
  nav-current:
    backgroundColor: "{colors.selected}"
    textColor: "{colors.action}"
    rounded: "{rounded.nav}"
    padding: "9px 12px"
  detail-panel:
    backgroundColor: "{colors.surface}"
    rounded: "{rounded.panel}"
    padding: "20px 22px"
  folder-count:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.blue}"
    rounded: "{rounded.nav}"
    padding: "1px 5px"
---

# Design System: Avion

## Overview

**Creative North Star: "Par Avion"**

The Par Avion direction draws on the marking used on airmail envelopes. The current design expresses that identity through warm paper, forest ink, and a photograph of a paper airplane at sign-in.

Inside the workspace, a compact top bar and quiet row dividers give mail and administrative records a consistent reading order. White surfaces and pale olive tints distinguish adjacent areas and active selections.

**Key Characteristics:**

- Paper-airplane photography at sign-in
- A shared top bar with single-pane Mailboxes and Mail flows on mobile
- Ruled tables and message lists with pale green selection

## Colors

A light paper ground carries forest ink and muted olive-gray secondary text.

### Primary

- Forest fills primary actions and outlines keyboard focus. Deep Forest darkens the primary fill on hover.

### Secondary

- Link Green serves links, healthy status text, and the active folder.

### Tertiary

- Brick Red identifies failures and destructive actions. The Danger Border supports outlined destructive controls and error messages.

### Neutral

- Warm Paper is the canvas, White is the working surface, and Pale Olive sets off table headers and sender initials.
- Forest Ink is the default text. Olive Gray supports metadata and hints. Inactive Gray serves disabled controls and unknown states.
- Olive Border edges controls and containers. Soft Divider separates rows. Selected Green marks the active destination or record.

### Named Rules

**The Selection Tint Rule.** Use the selected green tint for the current destination or record in navigation, folders, mail rows, and tables.

## Typography

Self-hosted Libre Franklin Variable serves headings, body copy, navigation, and controls. The fallback stack uses system UI and sans-serif. Tight heading tracking and stronger weights distinguish titles within the same family.

### Hierarchy

- Sign-in heading (34–50px, 650, 1.08 line height) anchors the entry form.
- Page heading (30–44px, 650, 1.1 line height) leads administrative pages. Mail folder headings use a smaller clamp (25–36px).
- Panel heading (18px, 700) names details and forms.
- Body (14px, 1.45 line height) carries records and form content. Field labels and status labels use 13px at 600. Table headers use 12px at 600, and message dates use 12px.

## Layout

- Administration uses one records column capped at 1240px. Selecting a mailbox opens its details in a focused view with a Back to mailboxes action. Domain, alias, admin, and contact editors open in dialogs. Mail settings use one column capped at 900px.
- Desktop Mail uses a folder rail, message list, and right-hand reader or composer. With that pane open, the rail is 164px and the remaining columns use a 0.75 to 1.25 fraction split, with a 280px minimum for the list. With the pane closed, the 184px rail sits beside a full-width list. At 960px and below, the folder picker and list give way to the reader or composer when opened. [Microsoft Outlook reading pane](https://support.microsoft.com/en-us/outlook/change-the-look-of-your-mailbox-in-outlook-com-and-outlook-on-the-web)
- Sign-in uses two equal columns with a 20px gap. The wordmark sits above a centered form capped at 370px, and the photograph fills its own column. At 720px and below, the photograph sits below the form in a centered 1.55:1 frame capped at 370px wide.

## Elevation & Depth

The sampled surfaces sit flat. White panels, pale tints, and thin rules carry the hierarchy.

**The Flat Surface Rule.** Separate work areas with surface color and hairline borders. Let the photograph supply visual depth at sign-in.

## Shapes

Controls use gently rounded corners (7px). Top navigation links and folder counts use a tighter curve (6px). Administrative tables, detail panels, and the desktop mail list use larger corners (12px). The entry photograph clips at 14px, and sender initials use a circular 32px container.

## Components

### Buttons and fields

Primary buttons use white text on Forest. Secondary controls use White with an Olive Border that darkens on hover. Destructive controls use Brick Red text and a Danger Border that darkens to Brick Red on hover. Link actions are underlined. Fields use a white fill and an olive border, with labels above. Keyboard focus uses a 2px Forest outline offset by 2px. Sign-in fields and the primary button have a 46px minimum height.

### Navigation

The white top bar puts Avion at the left, links with line icons in the middle, and account controls at the right. The active link has Selected Green fill. At 960px and below, the Menu button reveals stacked links and account controls beneath the brand.

### Tables and detail panels

Pale Olive table headers, horizontal row dividers, and right-aligned numeric columns support scanning. Selectable records expose a button in the row. The chosen row gets Selected Green fill and stronger text in its first cell. White detail panels group the record and its actions in a dedicated view. [GOV.UK Design System tables](https://design-system.service.gov.uk/components/table/)

### Mail folders and message list

Compose sits above the desktop folders. The active folder uses pale green fill, and unread counts sit in small white badges. Message rows pair sender initials with sender, subject, and date. At 960px and below, inbox subjects can wrap to two lines. Desktop subjects use one line. Unread messages use a forest dot and stronger sender and subject text. The open message uses the shared selection tint.

## Do's and Don'ts

- Do use the shared forest primary button for actions such as Compose, Sign in, and mailbox creation.
- Do right-align numeric table columns and use tabular numerals for usage figures.
- Do keep the section title, filters, and primary action close to the records they control.
- Don't use the destructive red treatment for routine controls.
- Don't carry the sign-in photograph into operational panels.
