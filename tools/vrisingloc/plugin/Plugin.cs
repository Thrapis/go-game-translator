using System.Security.Cryptography;
using BepInEx;
using BepInEx.Unity.IL2CPP;
using HarmonyLib;
using ProjectM.UI;
using GameStrings = Il2CppSystem.Collections.Generic.List<string>;

namespace VRisingBelarusian;

[BepInPlugin(Id, "V Rising Belarusian", "1.0.0")]
[BepInProcess("VRising.exe")]
public sealed class Plugin : BasePlugin
{
    private const string Id = "thrapis.vrising.belarusian";
    private const string Language = "Belarusian";
    private const string Label = "Беларуская";
    public override void Load()
    {
        var harmony = new Harmony(Id);
        try
        {
            var folder = Path.GetDirectoryName(typeof(Plugin).Assembly.Location)!;
            var stock = Path.Combine(Paths.GameRootPath, "VRising_Data", "StreamingAssets", "Localization");
            if (!File.Exists(Path.Combine(stock, Language + ".json")))
            {
                Log.LogWarning("Belarusian.json is missing. Reinstall the complete language mod.");
                return;
            }
            var expected = File.ReadAllText(Path.Combine(folder, "English.sha256")).Trim();
            using var english = File.OpenRead(Path.Combine(stock, "English.json"));
            using var sha = SHA256.Create();
            if (!string.Equals(expected, Convert.ToHexString(sha.ComputeHash(english)), StringComparison.OrdinalIgnoreCase))
            {
                Log.LogWarning("Stock English changed. Refresh the XLIFF and rebuild the Belarusian mod for this game version.");
            }
            harmony.Patch(AccessTools.Method(typeof(SettingsEntry_Dropdown), nameof(SettingsEntry_Dropdown.Initialize)),
                prefix: new HarmonyMethod(typeof(Plugin), nameof(LabelBelarusianOption)));
            Log.LogInfo("Belarusian language label hook installed.");
        }
        catch (Exception ex)
        {
            harmony.UnpatchSelf();
            Log.LogError($"Could not register Belarusian: {ex}");
        }
    }

    // The game discovers Belarusian.json alongside the stock tables. Keep its
    // original index and callback so selecting and saving the language is native.
    private static void LabelBelarusianOption(GameStrings options, Il2CppSystem.Action<int> onValueChange)
    {
        if (onValueChange?.Target?.TryCast<OptionsPanel_Interface.__c__DisplayClass68_0>() == null)
            return;
        for (var i = 0; i < options.Count; i++)
        {
            if (string.Equals(options[i], Language, StringComparison.OrdinalIgnoreCase))
            {
                options[i] = Label;
                return;
            }
        }
    }
}
