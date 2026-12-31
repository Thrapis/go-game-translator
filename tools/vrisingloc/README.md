# V Rising Belarusian localization

The Go tool uses an installed Windows client as its source. It reads
`VRising_Data/StreamingAssets/Localization` directly, including the stock
community-language JSON files.

```powershell
go run ./tools/vrisingloc extract -game "$game" -out xliff
go run ./tools/vrisingloc extract -game "$game" -prev xliff/en-be/localization.xlf -out refreshed

# Only needed when rebuilding the plugin itself. Run V Rising with the
# V Rising BepInEx pack installed once to generate the client's interop DLLs.
$env:VRISING_BEPINEX = "$game\BepInEx"
dotnet build tools/vrisingloc/plugin -c Release -o plugin-build

go run ./tools/vrisingloc compile -game "$game" -in xliff/en-be/localization.xlf `
  -plugin plugin-build/VRisingBelarusian.dll -out VRising-Belarusian.zip
```

Translate `en-be/localization.xlf`. The `en-uk`, `en-pl`, and `en-ru` files are
references. Keep the GUIDs, inline placeholders, and gender variant markers.
Single noun markers (`[m]`, `[f]`, `[n]`) can be changed to match the Belarusian
noun; multi-variant strings keep their selectors and line separators.

On refresh, only translations with the same GUID and identical English carry
forward. Compile uses the current English text for blank or missing targets
and preserves the stock code table. Stale translated sources and invalid
controls stop compilation. The plugin logs a warning if the installed
English file differs from the one used to compile the ZIP.

Install the V Rising BepInEx pack separately and then unzip the compiled mod
beside `VRising.exe`. Select **Беларуская** in the game's language dropdown.
The game discovers the additional `Belarusian.json` under
`VRising_Data/StreamingAssets/Localization`. The plugin displays its Belarusian
name in the native dropdown. For
matching Belarusian glyphs, use the separate Nocturne shared-assets and UI
font patches built for your game version.
