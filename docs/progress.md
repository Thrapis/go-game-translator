# Progress for game tools

Attach an observer to the context for **one operation**:

```go
import "github.com/Thrapis/go-game-translator/pkg/progress"

ctx = progress.WithObserver(ctx, func(u progress.Update) {
    // Display u.Phase and u.Detail, and the counts in u.Unit.
    // If u.Total == 0, display an indeterminate indicator.
})
```

Pass this context to an operation that already takes a context (for example
`deadlockloc.Pack`, `cp77loc.Build`, or `Depot.Download`). For operations
that did not take one, use the additive `…Context` variant (for example
`vrisingloc.CompileContext`). The original functions, CLI output, and tool
arguments remain available. No observer is installed by default.

## Contract

- **`Phase`** is a stable ID: `download`, `extract`, `convert`, `translate`,
  `generate`, `xliff`, `verify`, `package`, or `publish`. The same ID can occur
  more than once in an operation.
- **`Detail`** is optional display text, such as a language, substep, or
  format. Do not parse it or use it as an identifier.
- **`Completed`**, **`Total`**, and **`Unit`** describe one instance of a
  phase. Counts start at zero and are cumulative in that instance. Units
  are `files`, `bytes`, or `entries` (records, clips, chunks, or archive
  members as documented below). `Total = 0` means there is no denominator;
  work can still accumulate. An opaque phase can omit the unit and keep
  both counts at zero.
- An initial update starts each phase, and **`Done`** marks successful
  completion of that phase without changing its counts. A known total can
  be reached before validation or finalization finishes. Use the
  operation's result or error to decide overall success: a later phase can
  fail, and the adapter may roll back files counted in an earlier phase.
  Failed phases do not emit `Done`. Validation failures can return before
  any phase starts.
- Delivery is synchronous. Keep observers cheap and dispatch to the UI
  thread if needed. Bind observers per operation so concurrent runs are
  distinguishable. Observing progress does not change cancellation
  guarantees. There is no overall percentage or fixed phase sequence.

New adapters should pass the same context to delegated tools and reuse the
phase IDs above. Start a phase at the beginning of a real step. Count work
only when the unit has been processed successfully; call `Finish` after
the phase's final checks. Use totals from existing input lists or metadata.
For a file tree, collect eligible paths before processing file contents when
an observer is attached. Count inputs processed, including those that produce
no output after filtering their contents, so the total is known up front.
Label those counts as files processed rather than files written. Use an
indeterminate phase when the workload depends on finding the first match
or an external tool does not expose intermediate progress.

## Inventory

| Adapter / tool | Progress reported | Indeterminate or outside the Go adapter |
| --- | --- | --- |
| **Cyberpunk 2077** (`cp77loc`) | `SteamText.Download`: verified bytes across both depots. `StageInstalledArchives` and `StageRawText`: selected files copied. `Extract`: stock archives completed. `Export`, `Import`, and `Port`: eligible input files processed. XLIFF exports and `Update`: eligible CSV or source-locale JSON files processed per language, including inputs that yield no XLIFF. `Build`: import, port, verification, staging, and archive publication. | Path discovery and work inside a single archive have no separate count. Batch CR2W conversion and WolvenKit packing report opaque phases. |
| **Deadlock** (`deadlockloc`) | `SteamText.Download`: verified bytes, then selected text files staged. `StageText`: files copied. `Extract`: downloaded and staged files plus available artwork entries. `ExportXLIFF` and `Update`: eligible source groups prepared, then XLIFF files written. `Pack` / `PackFiltered`: XLIFF inputs processed, image inputs converted when enabled, VPK entries encoded, and the archive written. | Steam sign-in, manifest and SteamTracking snapshot lookup, individual CDN reads for artwork, and internal VPK verification have no separate count. |
| **Drunken Goddess Reflux** (`goddessloc`, `goddessvoice`, `unrealloc`, `binkwav`) | `SteamText.Download`: verified archive bytes. `ExtractText`: selected tables read and staged. `ExportXLIFF`: text assets processed and XLIFF files written. `Compile`: stock tables processed, edited assets and config written. `Build`: extraction, compilation, and IoStore patch output. `Prepare`: voice cache and pending takes. | In-flight TTS request, elapsed synthesis time, and work inside a single asset or audio clip are not estimated. |
| **The Coffin of Andy and Leyley** (`tcoaalxliff`, `csvsplit`) | `ExportXLIFF`: TXT rows paired and XLIFF sections written. `Compile`: input XLIFF sections applied and compiled TXT published. `Split`: CSV sections written. | Initial combined TXT/CSV parsing has no separate count. Artwork/CLD packaging is outside these Go tools. |
| **ReStory** (`unityloc`) | `Export`, `ExportStoryXLIFF`, `ExportInstalledXLIFF`, and `DumpContext`: first-match bundle search attempts, followed by output processing. `ListContext`: matching bundles inspected. XLIFF exports count processed UI keys or dialogue entries. `Update`: translated segments, then the XLIFF write. `Overlay`: the JSON overlay written. | First-match searches have an unknown total. Bundle discovery, individual bundle decompression, and dialogue discovery have no separate count. BepInEx package assembly is outside this tool. |
| **V Rising** (`vrisingloc`) | `Extract`: stock tables read, XLIFF documents generated, and output files written. `Compile`: English nodes processed, ZIP entries added, and the archive published. | No separate progress within one table read, XLIFF serialization, or ZIP finalization. Standalone font patch tooling is outside this adapter. |
| **Shared Unreal assets** (`unrealloc`) | `Extract`, `ExtractPrefix`, `ExtractDirectory`, `ExtractPak`, and `ExtractPakFonts`: selected assets extracted, with separate publication for bulk outputs. `Replace`: stock container bytes copied and edit files applied. `Patch`: edit files prepared, IoStore chunks encoded, and output files written. | Index parsing and discovery, individual compressed blocks, and package store construction have no separate count. `Inspect` is a diagnostic listing. |
| **Shared Unreal audio** (`binkwav`) | `Convert`: asset pairs decoded to WAV. `Cook`: audio inputs processed, including any alias generated for that input. | Decoding, resampling, and encoding inside an individual clip have no separate count. |
| **Shared Steam access** (`steamdepot`) | `Depot.Download`: selected, deduplicated files downloaded and verified. `DownloadSelected`: exact verified byte totals, advancing only after each completed file passes its whole-file check. | Login, manifest acquisition, and reads from `OpenFile` have no separate progress. Manifest listings and fingerprints do not transfer file contents. |
| **Config-driven translator** (`gametranslator`: Cyberpunk, Coffin, TaleWorlds, Titan Quest) | One shared `translate` phase counts matching files after extraction, translation, and composition for each file. | Directory discovery and the stages inside an individual file are not reported separately. TaleWorlds and Titan Quest have no standalone asset or mod-packaging adapter in this repository. |
