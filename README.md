# GB4 Blueprint Library Switcher (exe version)

[English](README.md) | [日本語](README_ja.md)

No Python required. Just double-click `GB4_Blueprint_Library.exe`.
The UI opens in your browser and lists your blueprints with thumbnails.
You can keep far more than the game's own limits (50 blueprints /
10 dioramas) in the library, and write back only the ones you want
to use into your save.

> **Unofficial tool.** This is a personally developed, unofficial tool
> and is not affiliated with the game's developer or publisher.
> Use it at your own risk. Because it rewrites your save data,
> **backing up your whole save folder beforehand is strongly
> recommended** (the tool also makes an automatic backup before
> rewriting, but do not rely on that alone).

## How to use

1. Quit the game completely.
2. Double-click `GB4_Blueprint_Library.exe`
   (a black console window appears and your browser opens automatically.
   Close the black window to exit the tool).
3. The save path is filled in automatically
   (`%LOCALAPPDATA%\GB4\Saved\SaveGames\GUNDAMBREAKER4.sav`).
4. Use "Import from save" to store your current blueprints in the library
   (the library accumulates in
   `%LOCALAPPDATA%\GB4_Blueprint_Library\library` and survives
   overwriting the EXE with a newer version. Duplicates are skipped
   automatically).
5. Select the blueprints you want and press "Write back to save".
   - Write-back adds them into free slots in the save
     (the save holds at most 50 blueprints / 10 dioramas.
     If you would exceed the limit, delete some on the save side first.
     Import anything you do not want to lose into the library first).
   - The original save is backed up automatically under
     `backups/YYYY-MM-DD/` inside the library folder
     (you can restore it from "Backup management").
6. Start the game and the blueprints you wrote back will be there.

If you want to create more than 50 blueprints, import them with step 4
each time you save a new blueprint in the game.

## Notes

- If Windows SmartScreen warns you, choose "More info" → "Run anyway"
  (this is a personally built, unsigned exe).
- **Steam Cloud sync**: if a conflict dialog appears, choose the local copy.
- While the game is running (or the save file is in use), operations that
  change the save are blocked automatically. Do write-backs and deletions
  after quitting the game.
- The `library` folder is your blueprint store. Backing up the whole
  folder is recommended.
- How the game behaves when opening a blueprint that contains parts you
  do not own, or one with an empty thumbnail, is unverified.

## Language selection

- Use the language selector at the top right to switch between
  日本語 (ja) / English (en) / 繁體中文 (zh-Hant) /
  简体中文 (zh-Hans).
  **The default is Japanese.** Your choice is saved in `config.json`
  and kept for the next launch. Switching reloads the page and changes
  the UI, detail labels, and part-name display together.

## Part-name CSV

- **The part-name CSV (`part_names.csv`) is not bundled with this tool
  or this repository.** If you want part names displayed, prepare your
  own CSV. (Without one, parts are shown by their raw IDs, and all
  features such as importing and writing back blueprints still work.)
- The "Browse…" button opens the standard Windows file picker and
  references the chosen `part_names.csv` at its original path
  (it is not copied). After editing the original CSV, press "Refresh"
  to reload it.
- The top of the page shows how many CSV rows were loaded
  (with a per-language ja/en/zh-Hant/zh-Hans breakdown) and the path.
  Rows whose language code is not one of the four below are skipped,
  and the number skipped (with a breakdown by code) is shown there
  and recorded in the debug log.
  If it says the CSV is not loaded, no CSV was found and raw IDs
  are shown.
- The CSV format is three columns, `language,ID,name` (UTF-8).
  Use one of `ja` (Japanese) / `en` (English) / `zh-Hant`
  (Traditional Chinese) / `zh-Hans` (Simplified Chinese) as the
  language code. `zh-TW` / `zh-HK` are accepted as aliases of
  `zh-Hant`, and `zh-CN` / `zh-SG` as aliases of `zh-Hans`.
  **Rows with any other language code (for example a bare `zh`)
  are skipped** — they are not treated as Japanese. The number of
  skipped rows is shown at the top of the page and in the log.
  Examples: `ja,HG_8001,HG ガンダム・エアリアル（頭）` /
  `en,HG_8001,HG Gundam Aerial (Head)` /
  `zh-Hant,Head_1_C,頭部1中央`.
  Attach positions can also be written in the same CSV by position ID
  (e.g. `ja,Arm_2_R,アーム 2 右`).
  Legacy two-column rows, `ID,name`, are read as Japanese (ja)
  for migration compatibility.
  A part with no row in the selected language is shown by its raw ID
  (there is no fallback to another language's name).
- By default the tool looks next to the exe and in
  `%LOCALAPPDATA%\GB4_Blueprint_Library\library\`.
  The library itself also lives under that folder.

## Check Update and logs

- The "Check Update" button checks GitHub Releases for the latest
  version. If a newer version exists you are notified, and one click
  overwrites `GB4_Blueprint_Library.exe` in place (same name, same
  location); the "Restart" button then launches the new EXE.
- **From v1.0.33 onward, Check Update needs no GitHub token and no
  account** (it checks the public repository unauthenticated).
  Unauthenticated access is subject to GitHub's rate limit; if you hit
  it, a message says so — wait a while and try again.
  A token saved in `config.json` by an older version is deleted
  automatically when v1.0.33 loads the config.
- Debug logs are created per launch under
  `%LOCALAPPDATA%\GB4_Blueprint_Library\logs\`
  (only the newest 20 are kept). Use "Open log folder",
  "Show latest log", and "Download latest log" at the top of the page
  to view them; a downloaded log can be attached to a bug report as-is.
  The contents of `part_names.csv` are never recorded.

## License

All rights reserved. Publishing this repository does not grant any
license to copy, modify, or redistribute it (no license file is
included).

## Changelog

### v1.0.12

- Detail view gained Builders Parts paint, weathering, and decals,
  plus body FORM / leg MOVE / backpack VISIBILITY / shield ATTACH.
  Tiling, glow, and scale conversions were updated to calibrated values.
- Library blueprint cards gained a "Duplicate" button, saving a new
  blueprint named "○○ copy".
- "Details / Edit" lets you edit a library blueprint's parameters
  directly (blueprint name, colour slots / glow / patterns /
  Builders Parts paint, weathering, decal colouring,
  backpack VISIBILITY, shield ATTACH).
  - Edits are saved only to the library file; the original save data
    is not changed.
  - A backup (`.bak_<date>`) of the original library file is made
    before saving.
  - The thumbnail is not updated after editing (re-saving in the game
    updates it).
  - To keep the original blueprint, duplicate it first and edit the copy.

### v1.0.13

- Removed the "parts used" list from the detail view (Builders Parts
  attach information is shown in the Builders Parts tabs).
- Detail/edit screens are now split into per-part tabs
  (Head / Torso / Right Arm / Left Arm / Legs / Backpack /
  Weapons & Shield / Builders Parts / Other). In-progress edits are
  kept when switching tabs.

### v1.0.14

- Fixed SD legs (SD_ parts) causing backpack parameters to land in the
  Legs tab so the Backpack tab never appeared. When backpack
  VISIBILITY is OFF, backpack parameters are not shown
  (the switch to turn it back ON is in the "Other" tab).
- Split the "Weapons & Shield" tab into Shooting Weapon /
  Melee Weapon / Shield.
- Builders Parts also got one tab each (BP1, BP2, …). Attach position,
  position, rotation, scale, paint details, and edit fields live in
  each BP tab.

### v1.0.15

- Part IDs (BpHG_…) are no longer shown inside Builders Parts tabs.
- Builders Parts colour slots are now multi-slot. The number of slots
  varies by part (3–6 in samples; e.g. the missile launcher has 6).
  Each slot's colour, metallic, roughness, panel line, and pattern can
  be viewed and edited. An edit applies only to that slot and does not
  affect other slots or parts.

### v1.0.16

- Added the "Current machine" display: the machine you are currently
  using, from the head of the save data, shown with its thumbnail.
  With "Show more details" ON you can see the same tabbed detail view
  as blueprints. "Save to library" stores the current machine as a
  blueprint in the library (you can specify the name when saving).
  The current machine itself cannot be edited or written back to the
  save (display and library saving only).
- Improved decal display. All recorded decals are shown with texture
  name, colour, and density; colour and density are editable for
  library blueprints.
  - Position, rotation, scale, DEPTH, emissive, metallic, roughness,
    and material override are unconfirmed, so they cannot be shown
    or edited.
  - Decals left at their defaults are not recorded in the save, so
    they are not shown. Only added/changed decals appear.

### v1.0.17

- Fixed gaps in the current machine's detail view.
  - A caution-mark texture name (e.g. `Ctn_HG_0781_00_oth`) contained
    an ID fragment that was mistaken for a part, shifting the Torso /
    Right Arm / Left Arm / Legs / Backpack labels so tabs and
    weathering did not appear. Fixed.
  - When several Builders Parts with the same ID were attached
    (e.g. the same BP ×8), only one was shown. BP1–BP8 are now all
    shown and editable. Main parts and weapons with the same ID are
    also shown per occurrence.
  - Decals and caution marks are now shown in their owning part's tab
    (caution-mark colour and density can also be viewed and edited).
  - Weathering is shown for every part changed from the default
    (completely default parts are not shown).
  - Position, rotation, and scale now appear even for parts bloated
    by decals.
  - Trailing reference IDs (skills etc.) no longer mix into the
    parts list.

### v1.0.18

- Weathering is now shown even for completely default parts
  (the six parts: Head, Torso, Right Arm, Left Arm, Legs, Backpack).
  When backpack VISIBILITY is OFF, the backpack entry is still hidden.
- Chipping texture is shown by name
  (Default / Red Rust / Black Rust / Green Rust / Light Metal /
  Dark Metal / Gold / Copper / Brass / Chrome Silver / Charcoal /
  Rust; unknown values show as codes).
  It can also be changed with a selector when editing library
  blueprints. Internal values that accompany a texture change are
  rewritten together.
- Added blueprint share strings. The "Share string" button on library,
  save, and current-machine cards outputs a string starting with
  `GB4BP1:`; pasting it into the import field at the top of the page
  imports it into the library (the name is the one inside the string,
  or one you enter at import time).
  - No thumbnail is included, so an imported blueprint's thumbnail is
    empty (re-saving in the game updates it).
  - How the game behaves with blueprints containing unowned parts or
    empty thumbnails is unverified. Check your backup before writing
    back.
  - Machines with a lot of decal projection data can produce long
    strings.
  - Diorama sharing is not supported.
- Also fixed items found by a display-gap self-check: pattern material
  override is now editable, glow display gaps when emissive is small
  are fixed, and position/rotation/scale are shown even when all zero
  or unrecorded.

### v1.0.19

- Added the "Select multiple" button. Pressing it enters selection
  mode, where whole blueprint/diorama cards can be clicked/tapped to
  select them (save side and library side alike; press again to exit;
  selected cards get a blue border). In selection mode, buttons inside
  cards (Duplicate, Delete, Details, Share string, Save, Write back,
  etc.) cannot be pressed. Press "Select multiple" again to return to
  normal mode. Selected items can be bulk-deleted, bulk-written-back,
  bulk-saved to the library, etc. with the "Bulk …" buttons under each
  heading. A "Clear all selection" button was also added.
  Checkboxes were made slightly larger and remain as the selection
  indicator (in selection mode, press the whole card).
- Made "Show more details" respond faster. Previously every press
  re-read all blueprints, the save, and the CSV, so you waited for the
  detail buttons to appear. Now it only toggles detail-button
  visibility using already-loaded data, so it applies immediately.
  The detail contents shown are unchanged.

### v1.0.20

- Moved the "Select multiple" button from the very top of the page to
  under each heading (blueprints in the current save / library
  blueprints / dioramas in the current save / library dioramas),
  before the bulk-operation buttons (bulk save to library, bulk
  delete, bulk write back). Selection mode is independent per heading
  (it does not affect cards under other headings).
- Bulk-operation buttons are now enabled only while that heading is in
  selection mode with at least one item selected (otherwise they are
  shown disabled).
- Share-string import is now the "Import share string" button under
  the library blueprints. Pressing it opens an import window
  containing the paste field, blueprint name, and import button.

### v1.0.21

- Fixed Japanese blueprint names showing as "????????" in the game.
  When writing a Japanese name during share-string import, saving the
  current machine to the library, duplicating, or editing a name, it
  is now written in the game's native format (UTF-16, negative length)
  (previously it was written as UTF-8, which the game could not read).
  Names with only ASCII characters keep the previous format.
- Japanese-named blueprints imported with older versions are also
  automatically corrected when written back to the save. For a
  blueprint already showing "????" in the game, delete that blueprint
  on the save side, then write it back from the library again.

### v1.0.22

- While the game is running or the save file is in use, operations
  that change the save data (writing back blueprints/dioramas,
  deleting blueprints/dioramas inside the save, including bulk
  operations) are now disabled.
  - A warning appears at the top of the page and the relevant buttons
    are disabled. Even if a button can somehow be pressed, the check
    is repeated right before execution and the operation is refused.
  - Reading, detail display, and library operations (duplicate, edit,
    delete, share strings, etc.) remain available.
  - After quitting the game, operations become available again within
    a few seconds (pressing "Refresh" also reflects it).
- Detection method and limits:
  - The game running is detected by looking for the
    `GB4-Win64-Shipping.exe` process with Windows `tasklist`.
  - The save file being in use is detected when another program has
    the file open and it cannot be opened for writing (sharing
    violation). If the game does not keep the save file open, this
    check cannot detect it (the process check is the main defence).
  - In environments where detection is impossible, the tool avoids
    blocking by mistake. The chance of slipping past detection is
    therefore not zero. As before, do write-backs and deletions after
    quitting the game.

### v1.0.23

- Moved the "Import share string" button from below the library
  blueprint card list to before the "Select multiple" button.
  Pressing it still opens the import window as before.

### v1.0.24

- Added a search box. All sections can be filtered instantly by
  blueprint/diorama name or part name (CSV name / part ID).
- Added view switching (card view / list view). Your choice is kept
  for the next launch.
- Each section heading (Current machine / Save blueprints / Library
  blueprints / Save dioramas / Library dioramas) can now be clicked
  to collapse it. Collapse state is also kept.
- Automatic save backups are now stored in date folders under the
  `backups` folder inside the library folder
  (e.g. `backups/2026-12-23/GUNDAMBREAKER4_20261223_171000_<operation>.sav`).
  Backups older versions made next to the save file
  (`GUNDAMBREAKER4.sav.bak_*` / `.backup_*`) also appear in the
  management screen.
- Added a "Backup management" screen.
  - Lists backups (date/time, operation, size) and lets you restore
    or individually delete them. The current save is backed up
    automatically before a restore. Restoring is not possible while
    the game is running.
  - You can choose how long backups are kept
    (1 day / 7 days / 14 days / 28 days / never delete; the default
    is "never delete"). Expired backups are auto-deleted only inside
    the `backups` folder; the save itself, library blueprints/
    dioramas, and legacy-format backups are never auto-deleted.

### v1.0.28

- The EXE name is now the fixed `GB4_Blueprint_Library.exe`.
  Check Update downloads the new EXE and overwrites the running EXE
  with the same name in the same place (the old EXE is temporarily
  moved aside as `.old` and deleted on the next launch; if the swap
  fails, the old EXE remains). After updating, the "Restart" button
  launches the new EXE.
- Migration: just this once, replace your previous EXE with the
  downloaded fixed-name EXE. After that, Check Update can overwrite
  in place.

### v1.0.27

- Saves whose blueprint records are not in slot-number order (e.g.
  other-platform saves), or whose first custom colour is not white,
  can now have their blueprint section detected (previously they
  produced a "blueprint section not found" error).
  Display and operations are in slot-number order.
- Also fixed detail display erroring for some blueprints.

### v1.0.26

- The EXE itself is now also attached to GitHub Releases, and
  Check Update prefers downloading the EXE asset (zip if there is
  no EXE).

### v1.0.25

- Added the "Check Update" button. It checks the latest version on
  GitHub Releases (`GOME-Z/GB4_Blueprint_Library`), notifies you if a
  newer version exists, and lets you download the EXE zip next to the
  EXE in one click (no automatic replacement; unzip and use the new
  EXE).
- At the time, the repository was private and a GitHub token had to be
  configured, but with the repository now public, **the token was
  abolished in v1.0.33** (see "Check Update and logs" above).

### v1.0.29 Speed-ups and fixes

- Faster listing/refresh (detail-parse caching + parallelisation +
  eliminating decal-ownership recomputation). Even with a large save
  of 50 blueprints, a few seconds the first time and under a second
  from the second time is the guideline.
- Library "bulk delete" is now processed in a single request.
- Fixed diorama listing mistakenly counting sub-objects inside a
  diorama as dioramas (usage could display over the limit).
- Save writing is now atomic (a crash mid-write is less likely to
  corrupt the save).
- Bulk selections are pruned on refresh so they never keep pointing
  at stale targets.

### v1.0.30 Fixes

- Fixed bulk-operation buttons never enabling because selecting
  multiple dioramas etc. left the selected count at 0. Refresh-time
  selection pruning was replacing the Set, so cards were updating the
  old Set. Pruning now only empties the contents before rendering,
  and cards always reference the current selection Set.
- Blueprints/dioramas deleted from the library no longer revive via
  auto-import from old folders: a deletion record is kept inside the
  library. Explicitly re-saving or re-importing registers them
  normally again.

### v1.0.31 Fixes and debug log

- Fixed a "blueprint section not found" error (and the current machine
  being unreadable) for saves where deleting blueprints in the game
  left gaps in the slot numbers (e.g. 7 blueprints numbered
  0,1,2,3,4,7,6). Saves with gaps now load as they are.
- When writing back from the library to the save, a free number that
  does not collide with existing slot numbers is assigned (using a
  gap if there is one).
- Deleting a blueprint inside the save now keeps the remaining slot
  numbers as they are instead of renumbering (matching the game's own
  behaviour). Diorama write-back also assigns free numbers and
  re-parses to verify before writing.
- Added a debug LOG file.
  - Location: created per launch as `gb4lib_<date/time>.log` under
    `%LOCALAPPDATA%\GB4_Blueprint_Library\logs\`. It does not
    disappear when the EXE is overwritten by an update. Only the
    newest 20 logs are kept.
  - Contents: launch/exit, version, save path, blueprint counts and
    slot numbers, current-machine load result, error details (which
    validation failed), and success/failure of write-back / delete /
    import / update checks.
  - Credentials and the contents of `part_names.csv` are not recorded
    (from v1.0.33 onward there are no credentials at all).
  - "Open log folder" at the top of the page opens the folder.
    "Show latest log" displays its contents, and
    "Download latest log" saves a file you can attach to a bug
    report as-is.

### v1.0.32 Multilingual support

- The language selector at the top right switches between
  日本語 (ja) / English (en) / 繁體中文 (zh-Hant). The default is
  Japanese; your choice is saved in `config.json` and kept for the
  next launch. Switching reloads the page and changes the UI, detail
  labels, and part-name display together.
- Built-in part/attach-position names were abolished in favour of
  `part_names.csv` lookup only. The CSV is the three-column format
  `language,ID,name` (see "Part-name CSV" above).
  Legacy two-column rows can be read as ja.
- `part_names.json`, which older versions created next to the exe, is
  no longer read (the file itself is not deleted).
- The CSV load display now includes per-language counts
  (ja/en/zh-Hant).
- The selected language is recorded in the debug log (the log wording
  itself is unchanged).

### v1.0.33 Repository made public, token abolished

- The repository was made public and an English README (`README.md`)
  was added (the Japanese version is `README_ja.md`). The EXE zip
  contains both the English and Japanese READMEs.
- The GitHub token for Check Update was abolished. Its settings UI,
  storage, and sending were all removed; the public repository's
  Releases API is checked unauthenticated. Rate-limit errors are
  shown in Japanese / English / Traditional Chinese.
- A token saved in `config.json` by an older version is deleted
  automatically when the config is loaded (other settings are kept).
- `part_names.csv` remains unbundled, as before. Prepare your own if
  you need it (see "Part-name CSV" above).

### v1.0.34 Language switching fix

- Fixed a bug where switching the language appeared to revert to
  Japanese: the language itself was saved, but the static UI text was
  never translated and the language selector kept showing Japanese.
  The static UI (headings, buttons, notes, placeholders, version
  label) is now translated on load and the selector shows the current
  language.
- The "operation" column in Backup management is now shown in the
  selected language as well.
- `part_names.csv` remains unbundled, as before.

### v1.0.35 Simplified Chinese, CSV language-code fix, BP tab labels

- Added 简体中文 (zh-Hans) as a fourth UI language (the default is
  still Japanese; your choice is saved in `config.json`).
- Fixed part names showing in the wrong language: CSV rows whose
  language code was not recognised used to be treated as Japanese
  and could overwrite the `ja` rows. The CSV language code must now
  be one of `ja` / `en` / `zh-Hant` / `zh-Hans` (aliases `zh-TW` /
  `zh-HK` → `zh-Hant`, `zh-CN` / `zh-SG` → `zh-Hans`); rows with
  any other code are skipped, and the skipped count with a
  breakdown by code is shown at the top of the page and recorded
  in the debug log (CSV names themselves are never logged).
  Per-file, per-language loaded counts are also logged, including
  how many duplicate rows with a different name overwrote an
  earlier row when several CSV files are read.
- In the detail view, Builder's Part tabs are now labelled only
  `BP1`–`BP8`; the part name is shown inside the tab only.
- `part_names.csv` remains unbundled, as before.

### v1.0.36 Current-Gunpla save corruption fix (important)

- Fixed a bug that could make the whole save unreadable in-game:
  saving the current Gunpla to the library **without first saving
  it as a blueprint in-game**, then writing that library file back
  to the save, inserted a skill-name field that blueprints do not
  have, shifting everything after it.
- A current Gunpla **without decals/caution marks** is now
  converted by removing that skill name; in many sample saves the
  converted body is byte-identical to the body of a blueprint saved
  in-game, so write-back is allowed (the automatic backup taken
  before write-back remains your safety net).
- A current Gunpla **with decals/caution marks**, with no motion
  set, or whose tail cannot be converted safely, can still be
  saved to the library, but writing it back is blocked and the
  reason is shown in the UI. Equivalence of the decal data with
  the blueprint format is not proven for the reported case, so
  this is blocked on the safe side. Please save it as a blueprint
  in-game first, then import it. Blueprints saved in-game that
  contain decals are unaffected and can be written back as before.
  The origin of library files synthesized from the current Gunpla
  is recorded in a sidecar file (`<name>.gb4bp.origin.json`); the
  `.gb4bp` format itself is unchanged.
- Library files created by older versions from the current Gunpla
  are now detected before write-back (single and bulk; if any one
  file is invalid, nothing is written) and blocked with an
  explanation, instead of corrupting the save. They are not
  repaired automatically: save the Gunpla as a blueprint in-game
  and import that instead.
- If you already wrote such a file back and the game can no longer
  read the save, restore the automatic backup taken just before
  that write-back (Backup management in this tool, under
  `library\backups\<date>\`). If Steam Cloud asks, choose the
  local version.
- Deleting / writing back blueprints no longer reorders the
  existing records in the save.
- `part_names.csv` remains unbundled, as before.

### v1.0.37 Temporary suspension of current-Gunpla save and sharing

- **"Save current Gunpla to library" is temporarily suspended.**
  It is not yet proven that a blueprint synthesized from the
  current Gunpla is equivalent to one saved in-game (see v1.0.36),
  so the button is disabled with the reason shown, and the server
  endpoint also rejects requests. The current Gunpla display and
  details remain available. Please save the Gunpla as a blueprint
  in-game first, then use "Import from save".
- **The share feature is temporarily suspended** (both share-string
  export and import, on the safe side), because share strings go
  through the same synthesis path. Buttons are disabled with the
  reason shown, and the server endpoints also reject requests.
- Importing, writing back, deleting, duplicating, and editing
  blueprints saved in-game work as before, as does the v1.0.36
  validation that blocks old current-Gunpla-derived library files.
- These features will be re-enabled once equivalence of
  current-Gunpla-derived records (including decals) with in-game
  blueprints is proven on real samples and write-back acceptance
  is confirmed on a real machine.
- `part_names.csv` remains unbundled, as before.

### v1.0.38 Part GUID remapping on write-back

- Fixed blueprints brought from another save showing "---" for
  part slots in-game (head/body/arms/legs/backpack/weapons/shield/
  Builder's Parts) even when you own those parts. The game judges
  slot display by the individual part instance GUID, not by part
  type ownership, and foreign blueprints still reference the
  origin save's instances.
- On write-back, part GUIDs are checked against your save's owned
  instances. If all match, the blueprint is written as before. If
  some do not match, a warning shows the count and asks whether to
  remap automatically (one dialog for bulk write-back). Choosing
  No writes the blueprint as-is.
- Remapping binds each part to an owned instance of the same part
  ID: the highest-level instance is chosen automatically, and on
  a tie the smallest GUID (lexicographic byte order). Parts you
  do not own cannot be remapped; they are written as-is and listed
  in the result dialog with the success count. Library files are
  never modified; conversion happens only on write-back, and the
  automatic backup is taken as before.
- `part_names.csv` remains unbundled, as before.

### v1.0.45 New: library sorting; fix diorama names in library

- Library blueprints and dioramas can now be sorted by name, date
  added (file time), size, or manually by dragging cards. Ascending /
  descending can be toggled; the chosen sort and manual order are
  saved in `config.json`.
- Fixed library diorama names sometimes being blank or wrong: the
  name was read from the first `BP_SM_D_OBJ` in the file, which can
  be a sub-object. It now reads the validated tail header (slot,
  timestamp and name checked), matching the in-save display.
- `part_names.csv` remains unbundled, as before.

### v1.0.44 Fix: GUID remapping could corrupt the save

- Fixed a bug where writing back a blueprint whose head (or other
  main part) had a non-zero tail field remapped the instance GUID
  4 bytes out of place, overwriting that field and making the game
  unable to recognize the save. GUID extraction now anchors on the
  slot-tail structure instead of a fixed offset from the block end.
  Confirmed on real hardware with a shared blueprint that triggered
  it (2027-01-02).
- Also fixed backpack/weapon GUIDs being skipped when the next
  weapon slots were empty ("None"); those parts now remap like the
  rest.
- Share-imported blueprints now get a blank thumbnail in the same
  checksum-less zstd format the game itself writes.
- `part_names.csv` remains unbundled, as before.

### v1.0.43 New: remove item-pack DLC receipt flags

- Added a tool to remove the five item-pack DLC receipt flags
  (`GAMEFLG_GET_DLC_RX78RECI`, `BOOST100`, `BOOST500`,
  `STARTDASH_PACK`, `REINFORCE_PACK`) from the save. A save from
  another account that contains these flags is rejected on start
  with "This data requires additional content" when the current
  account does not hold those packs; removing the flags was
  confirmed on real hardware to let such a save start.
- The removal UI appears only when "Show more details" is checked.
  It shows which of the five flags are present, asks for
  confirmation listing the flags, creates an automatic backup
  first, and is blocked while the game is running, like other
  save-changing operations. Use at your own risk, with the game
  closed and Steam Cloud sync paused (offline recommended).
- `part_names.csv` remains unbundled, as before.

### v1.0.42 Fix: HF_ parts not recognized

- Fixed arm parts with the `HF_` prefix (e.g. `HF_0043`) not being
  recognized as part IDs. Blueprints using them were counted as
  missing main parts, so share-string import failed with "part
  information is missing" (9 of 112 unique blueprints in the sample
  saves), and the same gap affected the owned-parts list, GUID
  extraction and the detail tabs.
- Verified with the longest blueprint in the samples (218,898
  bytes): share export, import back into the library with a
  byte-identical body, re-export producing the identical string,
  and write-back with GUID remapping all succeed.
- `part_names.csv` remains unbundled, as before.

### v1.0.41 Fix: same-ID parts remapped to the same instance

- Fixed GUID remapping binding several slots of the same part ID
  (e.g. two weapon slots) to the same best owned instance, which
  made the game show the weapon as not selected. Different foreign
  GUIDs now get different owned instances, consumed in the usual
  priority order (highest level first, ties by smallest GUID),
  avoiding instances already used elsewhere in the same Gunpla.
- If there are not enough owned instances, the extra slots are no
  longer stacked onto the same instance; they are written as-is
  and listed in the result dialog as "not enough owned instances".
- Blueprints already collapsed by earlier versions (two non-BP
  slots sharing one owned GUID) are now detected on write-back and
  the extra slot is rebound to another instance. Builder's Parts
  are exempt: sharing one owned BP across slots is normal.
- `part_names.csv` remains unbundled, as before.

### v1.0.40 Fix: owned parts reported as not owned in GUID remapping

- Fixed owned parts being reported as "part not owned" during GUID
  remapping. Decal joint names such as `HG_6060_J_bodyExtra_180`
  were mistaken for part IDs, shifting the main-part slots so the
  real arms/legs/backpack were skipped, and the body
  block was cut short so its real GUID was never remapped. Part ID detection now
  rejects IDs that are part of a longer string.
- MG main parts and EqMG/EqSD weapons (including L variants) are
  now recognised as parts, so they are included in the GUID check
  and remapping. A GUID that belongs to a different part ID is
  also treated as a mismatch and remapped to a same-ID instance.
- The remapping result dialog now shows failed parts by their
  `part_names.csv` name in the selected language (falling back to
  the part ID when the CSV has no row).
- `part_names.csv` remains unbundled, as before.

### v1.0.39 Fix: last Builder's Part slot missed by GUID remapping

- Fixed the last Builder's Part slot (e.g. BP8) sometimes being
  skipped by the v1.0.38 GUID check/remapping, leaving it showing
  "---" in-game. Depending on the blueprint, the bytes after the
  last BP's instance GUID take a different form than the pattern
  the tool searched for. GUID extraction now anchors on the BP
  block's internal structure, verified against 112 BP blocks in
  real samples.
- If a blueprint already written back still shows "---" for its
  last BP slot, import it into the library again (or use the
  library copy) and write it back with this version; the GUID
  check will now catch it.
- `part_names.csv` remains unbundled, as before.
- Share strings are back, except for the current Gunpla: exporting
  a share string from a save/library blueprint and importing share
  strings work again (UI and server side). Sharing the current
  Gunpla and "save current Gunpla to library" remain suspended
  until equivalence is proven. Imported share blueprints are
  treated as coming from another save, so the v1.0.38 GUID
  remapping flow applies on write-back.
- Fixed Builder's Part attach-position display: blocks whose length
  varies (patterns/decals etc.) were read at a fixed offset, so the
  attach position and transform could show as an unknown position
  code. Extraction now anchors on the BP block's internal structure,
  verified against in-game screenshots and all sample blueprints.
