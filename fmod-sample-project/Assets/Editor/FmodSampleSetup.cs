using System.IO;
using System.Linq;
using FMODUnity;
using UnityEditor;
using UnityEditor.SceneManagement;
using UnityEngine;

// Creates a small FMOD game the usual way: banks imported by FMOD's own settings, an emitter, a one-shot.
// Needs ci/fmod-setup.sh to have been run. Nothing here knows about Live Assets.
public static class FmodSampleSetup
{
    public static void Create()
    {
        var s = Settings.Instance;
        s.HasSourceProject = false;
        s.HasPlatforms = true;
        s.SourceBankPath = Path.GetFullPath("../fmod-local/examples/Build");
        s.ImportType = ImportType.StreamingAssets;
        s.BankLoadType = BankLoadType.All;
        s.HideSetupWizard = true;
        s.ShowBankRefreshWindow = false;
        EditorUtility.SetDirty(s);
        AssetDatabase.SaveAssets();
        EventManager.RefreshBanks();
        AssetDatabase.Refresh();

        var scene = EditorSceneManager.NewScene(NewSceneSetup.EmptyScene, NewSceneMode.Single);
        var cam = new GameObject("Camera").AddComponent<Camera>();
        cam.gameObject.AddComponent<StudioListener>();

        var ambience = new GameObject("Ambience").AddComponent<StudioEventEmitter>();
        var ev = EventManager.EventFromPath("event:/Ambience/Forest");
        if (ev == null) throw new System.Exception("event:/Ambience/Forest not found: were the banks imported?");
        ambience.EventReference = new EventReference { Path = ev.Path, Guid = ev.Guid };
        ambience.EventPlayTrigger = EmitterGameEvent.ObjectStart;

        new GameObject("Pinger").AddComponent<OkayPinger>();
        cam.gameObject.AddComponent<FmodProbe>().emitter = ambience;

        Directory.CreateDirectory("Assets/Scenes");
        EditorSceneManager.SaveScene(scene, "Assets/Scenes/Main.unity");
        EditorBuildSettings.scenes = new[] { new EditorBuildSettingsScene("Assets/Scenes/Main.unity", true) };
        PlayerSettings.fullScreenMode = FullScreenMode.Windowed;
        PlayerSettings.defaultScreenWidth = 480;
        PlayerSettings.defaultScreenHeight = 270;
        PlayerSettings.runInBackground = true;
        AssetDatabase.SaveAssets();
        Debug.Log("[fmod-sample] project created");
    }

    public static void Build()
    {
        string name = System.Environment.GetEnvironmentVariable("SAMPLE_TARGET") ?? "linux";
        var target = name == "win" ? BuildTarget.StandaloneWindows64 : name == "mac" ? BuildTarget.StandaloneOSX : BuildTarget.StandaloneLinux64;

        // On a Linux editor in batch mode FMOD's own build step did not get its native library into the
        // player, so make sure the logging library is enabled for the target.
        string root = "Packages/com.fmod.fmod-for-unity.v204/platforms/";
        string lib = name == "win" ? root + "win/lib/x86_64/fmodstudioL.dll"
            : name == "mac" ? root + "mac/lib/fmodstudioL.bundle" : root + "linux/lib/x86_64/libfmodstudioL.so";
        var imp = (PluginImporter)AssetImporter.GetAtPath(lib);
        imp.SetCompatibleWithPlatform(target, true);
        imp.SetExcludeFromAnyPlatform(target, false);
        imp.SetPlatformData(target, "CPU", name == "mac" ? "AnyCPU" : "x86_64");
        imp.SaveAndReimport();

        var report = BuildPipeline.BuildPlayer(new BuildPlayerOptions
        {
            scenes = EditorBuildSettings.scenes.Select(x => x.path).ToArray(),
            locationPathName = name == "win" ? "Build/Win/fmodsample.exe" : name == "mac" ? "Build/Mac/fmodsample.app" : "Build/Linux/fmodsample.x86_64",
            target = target,
            options = BuildOptions.Development,
        });
        Debug.Log($"[fmod-sample] build result: {report.summary.result}");
        EditorApplication.Exit(report.summary.result == UnityEditor.Build.Reporting.BuildResult.Succeeded ? 0 : 1);
    }
}
