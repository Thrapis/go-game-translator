# Go game adapters

Import packages from `github.com/Thrapis/go-game-translator/pkg/`. The command
paths in `tools/` are retained. `Main` is a CLI entry point; library callers use
the operations below. Where both forms exist, use `…Context` for cancellation
and an optional `progress.WithObserver`.

## Inventory

| Adapter | Supported input and work | Output and identity | Public operations | Integration overlap or gap at the start of this work |
|---|---|---|---|---|
| Cyberpunk 2077 (`cp77loc`) | Windows Steam manifests and installed base/Phantom Liberty text archives; WolvenKit JSON, Crowdin CSV, and XLIFF; caller-selected source, references, and replacement locale | Archive metadata; original archive paths; WolvenKit `base/` and `ep1/` trees; XLIFF keeps source resource paths and entry IDs (`@male` for the male variant); packed `.archive` | `TextLocaleCatalog`, `ReferenceLanguages`, `ReplacementSlots`, `InspectSteamText`, `SteamText.Files/Download`, `TextLocalesFor`, `StageInstalledArchives`, `StageRawText`, `Extract`, `ExportTextXLIFFWithOptions`, `Build`, and the existing [conversion APIs](#public-additions) | WolvenKit is required for archive extraction and packaging. |
| Deadlock (`deadlockloc`) | Installed localization files, Steam, English-only SteamTracking, or a staged language tree; optional VPK artwork; source and official reference pairs; text-only or text-plus-art VPK | Manifest metadata plus staged paths; per-group `.xlf` with stock token IDs; VPK and optional extracted artwork | `InspectSteamText`, `SteamText.ManifestID/Files/Download`, `DiscoverText`, `StageText`, `Extract`, `ExportXLIFF`, `Update`, `Pack`, `PackFiltered` | Bellingua repeats Steam depot/text selection, byte accounting and grouped local text selection. Existing Steam extract also processes artwork and legacy `Pack` applies a review-state rule. |
| Drunken Goddess Reflux (`goddessloc`) | Steam or installed Windows IoStore pair and companion Pak, or extracted localization text assets; optionally carry previous Belarusian XLIFF | `en-{be,ja,ru,pl}/localization.xlf` keyed by asset and stock key; compiled assets or loadable Belarusian `.pak/.utoc/.ucas` overlay | `InspectSteamText`, `SteamText.ManifestID/Files/Download`, `DiscoverArchives`, `ExtractText`, `ExportXLIFF`, `Compile`, `Build` | The external scripts supply depot IDs and paths and call `unrealloc` for extraction and packaging. |
| ReStory (`unityloc`) | Installed Unity bundles or extracted UI tables; Russian UI/dialogue and official English references; optionally carry XLIFF forward via a caller-supplied translator | Language JSON; `Localization.xlf` by stock key; `RestoryStory.xlf` by stock hex ID; loader overlay JSON | `List`, `Dump`, `Export`, `ExportInstalledXLIFF`, `ExportXLIFF`, `ExportStoryXLIFF`, `PlanUpdate`, `Update`, `Overlay` | CLI-only update planning; local wrapper supplies installed bundle paths and game field mappings. |
| V Rising (`vrisingloc`) | Installed client stock language tables, optional previous XLIFF, filtered Belarusian XLIFF and a built client plugin | Stock JSON; `en-{be,uk,pl,ru}/localization.xlf` keyed by GUID; Belarusian client ZIP | `Extract`, `Compile`, `CompileFromStock` | No Bellingua adapter; packaging previously required a live install path even when stock was pinned. |
| The Coffin of Andy and Leyley (`tcoaalxliff`) | Canonical English combined localization TXT, optional aligned reference/translated TXT, or translated XLIFF with a mod identity TXT | Section XLIFF keyed by source row index; rebuilt dialogue TXT with the mod language, font and credits | `ExportXLIFF`, `ExportSourceXLIFF`, `Compile`, `CompileWithIdentity` | Source-only export previously needed a target template and compile read identity from the output file. |
| Mount & Blade (`taleworld` analyzer), Titan Quest (`titanquest` analyzer) | Configured delimited text and engine markup | Translated delimited text via `gametranslator` | `gametranslator.Load`, `Job.Run` (internal analyzer plugins) | The config-driven runner was CLI-only. |

| Shared or asset tool | Input → operation → output | Public operations / CLI-only work |
|---|---|---|
| `steamdepot` | Steam app/depot/manifest → anonymous or QR access → manifest metadata, selected verified files or random-access file reads | `OpenAnonymous`, `NewQRLogin`, `Depot.ManifestID/Files/FileFingerprint/FileInfo/Download/OpenFile`, `DownloadSelected`, `AccessDeniedError`; CLI owns flags, QR rendering and the explicit credential removal action. |
| `progress` | Context and measured work → synchronous phase updates | `WithObserver`, `Observed`, `Start`, `StartCount`, `Tracker` methods; no CLI. |
| `gametranslator` | YAML configuration + localization tree → preserve markup and machine-translate text → output tree | `Load`, `Job.LogLevel/Run`, `RunError`. Supports configured Cyberpunk CSV, Coffin CSV/TXT and delimited game plugins. |
| `unrealloc` | Unreal IoStore TOC/container or Pak → inspect, extract, replace, build patch | `Inspect`, `Extract`, `ExtractPrefix`, `ExtractDirectory`, `ExtractPak`, `ExtractPakFonts`, `Replace`, `Patch`; the Pak font path is an asset operation. |
| `csvsplit` | Combined Coffin dialogue CSV → CSV per section | `Split`. |
| `goddessvoice` | Goddess XLIFF, voice IDs, prepared delivery cues, reference WAVs → plan/reuse/generate voice takes | `Prepare`; separate from text packaging. |
| `binkwav` | Bink Audio → WAV; Goddess stock voice and replacement audio → cooked replacement voice assets | `Convert`, `Cook`; separate from XLIFF. |

## Ownership for new and existing adapters

Adapters own supported game paths, locale mappings, resource selection and
formats, stable XLIFF identities, and building game artifacts. Shared libraries
own transport, archive and format mechanics. CLI front ends call the same public
operations as Go consumers. Add capabilities only where the game supports them.
Bellingua chooses when to run operations and owns snapshot retention, version
comparisons, database and review state, target filtering, UI, and artifact
serving. Keep those policies and types out of the adapters. A destination slot
is a caller choice where the game supports one.

Put reusable entry points in `pkg/` and keep existing CLI behavior through
wrappers. When a game has a Steam workflow, keep app/depot IDs, path selection
and locale mappings in that game package. Inspection takes a caller-selected
depot opener and returns metadata for a pinned selection; acquiring that
selection uses the same manifest. A local adapter can instead take an install
path or explicit files. Test stable XLIFF file names and unit IDs across
source/reference exports, as well as failures and observed progress.

## Public additions

```go
// steamdepot
type OpenFunc func(context.Context, uint32, uint32, uint64) (*Depot, error)
func (*Depot) FileInfo(path string) (FileInfo, error)
func DownloadSelected(ctx context.Context, parent string, selections []Selection) (string, error)

// cp77loc
func TextLocaleCatalog() []TextLocale
func ReferenceLanguages(sourceLocale string) ([]TextLocale, error)
func ReplacementSlots() []TextLocale
func InspectSteamText(ctx context.Context, opts SteamTextOptions) (*SteamText, error)
func (*SteamText) Files() []SteamTextFile
func (*SteamText) Download(ctx context.Context, parent string) (string, error)
func TextLocales(destination string, references []string) ([]string, error)
func TextLocalesFor(opts TextOptions) ([]string, error)
func StageInstalledArchives(ctx context.Context, installed, out string, locales []string) ([]StagedFile, error)
func StageRawText(ctx context.Context, raw, out string, locales []string) ([]StagedFile, error)
func ExportTextXLIFF(ctx context.Context, raw, out, destination string, references []string) error
func ExportTextXLIFFWithOptions(ctx context.Context, raw, out string, opts TextOptions) error

// deadlockloc
func InspectSteamText(ctx context.Context, opts SteamTextOptions) (*SteamText, error)
func (*SteamText) ManifestID() uint64
func (*SteamText) Files() []SteamTextFile
func (*SteamText) Download(ctx context.Context, out, stagingParent string) error
func DiscoverText(ctx context.Context, input string, languages []string) ([]string, error)
func StageText(ctx context.Context, input, out string, languages []string) ([]string, error)
func PackFiltered(ctx context.Context, opts PackOptions) (PackResult, error)

// goddessloc
func InspectSteamText(ctx context.Context, opts SteamTextOptions) (*SteamText, error)
func (*SteamText) ManifestID() uint64
func (*SteamText) Files() []steamdepot.FileInfo
func (*SteamText) Download(ctx context.Context, parent string) (string, error)
func DiscoverArchives(game string) (Archives, error)
func ExtractText(ctx context.Context, archives Archives, out string) error
func Build(ctx context.Context, opts BuildOptions) (Archives, error)

// unityloc (ReStory)
func ExportInstalledXLIFF(ctx context.Context, game, out string) error
func PlanUpdate(ctx context.Context, previous, fresh string) (UpdatePlan, error)
func ListContext(ctx context.Context, in, filter string, classes []int32, out io.Writer) error
func DumpContext(ctx context.Context, in, filter string, id int64, out string) error

// vrisingloc
func CompileFromStock(ctx context.Context, english, translation, plugin, out string) error

// tcoaalxliff
func ExportSourceXLIFF(ctx context.Context, source, out, sourceLang, targetLang string) error
func CompileWithIdentity(ctx context.Context, sourcePath, identityPath, dir, out string) error

// gametranslator
func Load(path string) (*Job, error)
func (*Job) LogLevel() string
func (*Job) Run(ctx context.Context, log *slog.Logger) error

// progress
func StartCount(ctx context.Context, phase Phase, detail string, unit Unit, total int64) Tracker
```

`FileInfo` carries the slash-separated path, uncompressed size in bytes and
lowercase manifest SHA-1. Deadlock adds `RelativePath` for the grouped text
tree; Cyberpunk returns the depot and manifest IDs on each archive. The
inspection methods do not fetch chunks. `errors.As(err, &denied)` with
`var denied *steamdepot.AccessDeniedError` detects explicit Steam denials
through adapter wrapping. For signed-in access, pass `login.Open` from
`steamdepot.NewQRLogin`; the caller owns the session and challenge UI.

Use the context from `progress.WithObserver` throughout an operation.
`DownloadSelected` and the adapter download methods count **verified
uncompressed bytes** across selected files. Bytes advance after the complete
file passes verification. Local staging counts selected files copied.
First-match Unity bundle searches and opaque WolvenKit work remain
indeterminate. A `Done` update finishes a phase; use the operation result to
decide whether the whole operation succeeded.

## Integration examples

The caller supplies directories and retains or discards them as appropriate.
For Cyberpunk, inspect first and compare `text.Files()` to the caller's saved
fingerprints. If the caller elects to acquire this revision:

```go
locales, err := cp77loc.TextLocales("cz-cz", []string{"en", "uk", "pl"})
if err != nil {
    return err
}
text, err := cp77loc.InspectSteamText(ctx, cp77loc.SteamTextOptions{
    Locales: locales, OpenDepot: login.Open,
})
if err != nil {
    return err
}
// The caller can stop here for a metadata-only check.
archives, err := text.Download(ctx, stagingParent)
if err != nil {
    return err
}
if err := cp77loc.Extract(ctx, archives, raw, strings.Join(locales, ","), wolvenKitCLI); err != nil {
    return err
}
return cp77loc.ExportTextXLIFF(ctx, raw, xliffOut, "cz-cz", []string{"en", "uk", "pl"})
```

At build time, after the caller validates the pinned revision and prepares a
filtered XLIFF tree, it passes `cp77loc.BuildOptions{Raw: raw, XLIFF: filtered,
WolvenKit: wolvenKitCLI, DestinationLocale: "cz-cz", Output: archivePath}` to
`cp77loc.Build`. Deadlock similarly pairs `InspectSteamText` and
`SteamText.Download`, then calls `ExportXLIFF` for each language pair and
`PackFiltered` with `TextOnly: true` and caller-filtered XLIFF.

For a Deadlock text-only VPK, set `PackOptions.DestinationLanguage` in either
`Pack` or `PackFiltered` to choose which stock language the mod replaces. The
default is `en`. Use a project locale code from Deadlock's locale mapping
(for example, `uk`, `ru`, or `pl`) and keep English as the XLIFF source. To
replace Ukrainian, stage English stock text for XLIFF export and the
corresponding Ukrainian stock text for packaging:

| Purpose | Example project path |
|---|---|
| English source for XLIFF export | `text/en/ui/citadel_main_english.txt` |
| Ukrainian stock for `DestinationLanguage: "uk"` | `text/uk/ui/citadel_main_ukrainian.txt` |
| Resulting VPK entry | `resource/localization/ui/citadel_main_ukrainian.txt` |

Keep the relative directories from the English XLIFF `original` paths.
Projects with top-level language folders may omit `text/`. A group with
eligible translations needs its matching destination file and token IDs;
missing files or tokens fail the build. Untranslated tokens, excluded
targets, and destination-only tokens retain their stock text. `Pack` skips
targets marked `needs-review-translation`; `PackFiltered` uses the caller's
selection regardless of review state and rejects invalid targets.

For a local V Rising installation, export stock and references once and build
from the pinned English table later:

```go
if err := vrisingloc.ExtractContext(ctx, gameDir, stage, ""); err != nil {
    return err
}
// Import en-be/localization.xlf and the reference files in the caller.
// Later, pass the caller's selected translations to the compiler.
return vrisingloc.CompileFromStock(ctx, filepath.Join(stage, "stock", "English.json"),
    filteredXLIFF, pluginDLL, zipPath)
```

## Cyberpunk text languages

The [Windows base content depot](https://steamdb.info/depot/1091501/) (app
`1091500`, depot `1091501`) and [Windows Phantom Liberty content depot](https://steamdb.info/depot/2138330/)
(app and depot `2138330`) list the same 19 official text languages. Each filename
below appears under `archive/pc/content/` in the base game and `archive/pc/ep1/`
in Phantom Liberty. The [game locale codes](https://github.com/CDPR-Modding-Documentation/Cyberpunk-Modding-Docs/blob/main/modding-guides/everything-else/how-to-translate-a-mod.md#internal-naming-convention-for-supported-languages)
are the WolvenKit directories under `base/localization/` and `ep1/localization/`.

| Language | Game locale | XLIFF tag | Archive filename (both depots) |
|---|---|---|---|
| Arabic | `ar-ar` | `ar` | `lang_ar_text.archive` |
| Czech | `cz-cz` | `cs` | `lang_cs_text.archive` |
| German | `de-de` | `de` | `lang_de_text.archive` |
| English | `en-us` | `en` | `lang_en_text.archive` |
| Spanish (Spain) | `es-es` | `es-ES` | `lang_es-es_text.archive` |
| Spanish (Latin America) | `es-mx` | `es-MX` | `lang_es-mx_text.archive` |
| French | `fr-fr` | `fr` | `lang_fr_text.archive` |
| Hungarian | `hu-hu` | `hu` | `lang_hu_text.archive` |
| Italian | `it-it` | `it` | `lang_it_text.archive` |
| Japanese | `jp-jp` | `ja` | `lang_ja_text.archive` |
| Korean | `kr-kr` | `ko` | `lang_ko_text.archive` |
| Polish | `pl-pl` | `pl` | `lang_pl_text.archive` |
| Portuguese (Brazil) | `pt-br` | `pt-BR` | `lang_pt_text.archive` |
| Russian | `ru-ru` | `ru` | `lang_ru_text.archive` |
| Thai | `th-th` | `th` | `lang_th_text.archive` |
| Turkish | `tr-tr` | `tr` | `lang_tr_text.archive` |
| Ukrainian | `ua-ua` | `uk` | `lang_ua_text.archive` |
| Chinese (Simplified) | `zh-cn` | `zh-CN` | `lang_zh-cn_text.archive` |
| Chinese (Traditional) | `zh-tw` | `zh-TW` | `lang_zh-tw_text.archive` |

Use `TextLocaleCatalog()` for the source selector and documented base/expansion
availability. `ReferenceLanguages(sourceLocale)` excludes only the selected
source. `ReplacementSlots()` lists the official locations supported by `Build`,
including the source slot itself. Pass game locale codes for source and
replacement, and XLIFF tags for target and references. For example:

```go
opts := cp77loc.TextOptions{
    SourceLocale: "en-us", TargetLanguage: "be", DestinationLocale: "jp-jp",
    References: []string{"ru", "ja"},
}
locales, err := cp77loc.TextLocalesFor(opts) // en-us, jp-jp, ru-ru; Japanese once
if err != nil {
    return err
}
// Acquire and extract these locales, or stage them from an existing raw tree.
return cp77loc.ExportTextXLIFFWithOptions(ctx, raw, xliffOut, opts)
```

The options-based export writes the translation input to `translation/` and
references to `references/<tag>/`, so the translation target can also be
requested as an official reference. Pass the same `SourceLocale` and
`DestinationLocale` to `Build`, with the filtered translation XLIFF as input.
The options-based export preserves ordinary source text in any script and
does not borrow source strings from the replacement slot. The original
`TextLocales` and `ExportTextXLIFF` keep the Russian-to-Belarusian workflow
and its layout (`be/`, `en/`, `uk/`, etc.), including the legacy
Cyrillic filter and subtitle recovery. `Build` defaults to Russian when no
source is supplied.

Steam inspection with no locale selection checks the full catalog. The
standalone extraction and local staging defaults remain the original five
locales. Pass an explicit list for other selections. The combined Steam and
staging/export workflows require both Windows content sets for each requested
locale. A base-only installation, older manifest, or incomplete WolvenKit
tree can therefore fail with the missing locale and archive or JSON path.
Missing counterpart resources or token IDs within an otherwise available
reference leave the corresponding XLIFF targets empty. Steam may require
authorized access to both depots. The catalog does not cover macOS depots
or speech packs.

## Remaining gaps by adapter

- **Cyberpunk:** Archive extraction and packaging require WolvenKit. The Steam
  selection covers Windows base and Phantom Liberty text archives.
- **Deadlock:** Steam requires authorized access. SteamTracking is English
  only. Existing artwork extraction and packaging are separate from the
  metadata-only/text-only Steam flow.
- **Goddess:** Steam packages the stock text within a shared IoStore container;
  downloading it retrieves the whole selected archive. Voice production and
  font work remain separate.
- **ReStory:** The built-in installed export supplies English references.
  Packaging produces `translations.json`; the BepInEx loader/template and its
  runtime language-slot configuration are external.
- **V Rising:** The text ZIP requires a prebuilt plugin. The Nocturne shared
  asset and UI font patches are separate.
- **Coffin:** Reference inputs must already be aligned TXT; converting external
  CSV/CLD references, wrapping TXT into CLD and lettering artwork are separate.
  IDs are stable against a pinned canonical TXT, not across rows inserted or
  removed in a later game version.
- **Mount & Blade / Titan Quest:** Configured machine translation is available.
  No stock discovery, standalone mod packaging, or reference/XLIFF workflow.
