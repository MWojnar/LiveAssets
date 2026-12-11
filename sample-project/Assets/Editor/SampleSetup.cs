using System.IO;
using System.Linq;
using UnityEditor;
using UnityEditor.SceneManagement;
using UnityEditor.U2D;
using UnityEngine;
using UnityEngine.U2D;
using UnityEngine.UI;

// Creates a small stand-in "game" the way a normal project would look. Nothing here knows about Live Assets.
public static class SampleSetup
{
    static Color[] Checker(int w, int h, Color a, Color b, int cell)
    {
        var px = new Color[w * h];
        for (int y = 0; y < h; y++)
            for (int x = 0; x < w; x++)
                px[y * w + x] = ((x / cell + y / cell) % 2 == 0) ? a : b;
        return px;
    }

    static void Write(string file, int w, int h, Color[] px)
    {
        var t = new Texture2D(w, h, TextureFormat.RGBA32, false);
        t.SetPixels(px);
        Directory.CreateDirectory(Path.GetDirectoryName(file));
        File.WriteAllBytes(file, file.EndsWith(".jpg") ? t.EncodeToJPG(90) : t.EncodeToPNG());
        Object.DestroyImmediate(t);
    }

    // Four differently coloured quadrants, for the sliced sheet.
    static Color[] Quadrants(Color[] c)
    {
        var px = new Color[256 * 256];
        for (int y = 0; y < 256; y++)
            for (int x = 0; x < 256; x++)
            {
                var col = c[(x / 128) + 2 * (y / 128)];
                px[y * 256 + x] = ((x / 16 + y / 16) % 2 == 0) ? col : col * 0.6f;
            }
        return px;
    }

    static void WriteSet(string root, bool v2)
    {
        Color d(Color c) => c * 0.5f;
        Color a = v2 ? new Color(0.1f, 0.9f, 0.2f) : new Color(0.9f, 0.15f, 0.1f);
        Color b = v2 ? new Color(0.1f, 0.8f, 0.9f) : new Color(0.95f, 0.6f, 0.1f);
        // v2 hero has a different size on purpose
        Write($"{root}/Art/Characters/hero.png", v2 ? 128 : 256, v2 ? 384 : 256, Checker(v2 ? 128 : 256, v2 ? 384 : 256, a, d(a), 32));
        Write($"{root}/Art/Sheets/tiles.png", 256, 256, Quadrants(v2
            ? new[] { Color.green, Color.cyan, new Color(0.5f, 1f, 0.5f), new Color(0, 0.6f, 0.6f) }
            : new[] { Color.red, Color.yellow, Color.magenta, new Color(1f, 0.5f, 0f) }));
        Write($"{root}/Art/Props/crate.jpg", 256, 256, Checker(256, 256, b, d(b), 64));
        Write($"{root}/Art/Props/crate_normal.png", 64, 64, Checker(64, 64, new Color(0.5f, 0.5f, 1f), new Color(0.5f, 0.5f, 1f), 8));
        Write($"{root}/Art/UI/button.png", 256, 128, Checker(256, 128, a, Color.white, 16));
        Write($"{root}/Art/Atlased/coin.png", 256, 256, Checker(256, 256, b, d(b), 128));
        Write($"{root}/Resources/Loaded/banner.png", 256, 256, Checker(256, 256, a, b, 64));
    }

    public static void Create()
    {
        WriteSet("Assets", false);
        WriteSet("TestInputs/v2", true);
        AssetDatabase.Refresh();

        foreach (var p in new[] { "Art/Characters/hero.png", "Art/Sheets/tiles.png", "Art/UI/button.png", "Art/Atlased/coin.png", "Resources/Loaded/banner.png" })
        {
            var imp = (TextureImporter)AssetImporter.GetAtPath("Assets/" + p);
            imp.textureType = TextureImporterType.Sprite;
            imp.spriteImportMode = SpriteImportMode.Single;
            imp.mipmapEnabled = false;
            if (p.Contains("tiles"))
            {
                imp.spriteImportMode = SpriteImportMode.Multiple;
#pragma warning disable 618
                imp.spritesheet = Enumerable.Range(0, 4).Select(i => new SpriteMetaData
                {
                    name = "tile" + i,
                    rect = new Rect((i % 2) * 128, (i / 2) * 128, 128, 128),
                    alignment = (int)SpriteAlignment.Center,
                }).ToArray();
#pragma warning restore 618
            }
            imp.SaveAndReimport();
        }
        var nimp = (TextureImporter)AssetImporter.GetAtPath("Assets/Art/Props/crate_normal.png");
        nimp.textureType = TextureImporterType.NormalMap;
        nimp.SaveAndReimport();

        EditorSettings.spritePackerMode = SpritePackerMode.AlwaysOnAtlas;
        var atlas = new SpriteAtlas();
        atlas.Add(new Object[] { AssetDatabase.LoadAssetAtPath<Texture2D>("Assets/Art/Atlased/coin.png") });
        AssetDatabase.CreateAsset(atlas, "Assets/Art/Atlased/coins.spriteatlas");

        var mat = new Material(Shader.Find("Standard"));
        mat.mainTexture = AssetDatabase.LoadAssetAtPath<Texture2D>("Assets/Art/Props/crate.jpg");
        mat.SetTexture("_BumpMap", AssetDatabase.LoadAssetAtPath<Texture2D>("Assets/Art/Props/crate_normal.png"));
        mat.EnableKeyword("_NORMALMAP");
        AssetDatabase.CreateAsset(mat, "Assets/Art/Props/crate.mat");
        AssetDatabase.SaveAssets();

        var scene = EditorSceneManager.NewScene(NewSceneSetup.EmptyScene, NewSceneMode.Single);
        var cam = new GameObject("Camera").AddComponent<Camera>();
        cam.orthographic = true;
        cam.orthographicSize = 3f;
        cam.transform.position = new Vector3(0, 0, -10);
        cam.clearFlags = CameraClearFlags.SolidColor;
        cam.backgroundColor = new Color(0.15f, 0.15f, 0.15f);
        cam.gameObject.AddComponent<ShotTaker>();
        var light = new GameObject("Light").AddComponent<Light>();
        light.type = LightType.Directional;
        light.transform.rotation = Quaternion.Euler(20, 10, 0);

        SpriteRenderer Sprite(string name, Sprite s, float x, float y)
        {
            var go = new GameObject(name);
            var sr = go.AddComponent<SpriteRenderer>();
            sr.sprite = s;
            go.transform.position = new Vector3(x, y, 0);
            return sr;
        }

        Sprite("hero", AssetDatabase.LoadAssetAtPath<Sprite>("Assets/Art/Characters/hero.png"), -6.2f, 1f);
        var tiles = AssetDatabase.LoadAllAssetsAtPath("Assets/Art/Sheets/tiles.png").OfType<Sprite>().OrderBy(s => s.name).ToArray();
        // Laid out in a row (not their sheet arrangement) so slicing is visible.
        for (int i = 0; i < tiles.Length; i++) Sprite(tiles[i].name, tiles[i], -4.3f + i * 0.9f, 1f - (i % 2) * 0.9f).transform.localScale = Vector3.one * 0.65f;
        var quad = GameObject.CreatePrimitive(PrimitiveType.Quad);
        quad.name = "crate";
        quad.GetComponent<MeshRenderer>().sharedMaterial = mat;
        quad.transform.position = new Vector3(0.6f, 1f, 0);
        quad.transform.localScale = Vector3.one * 2.56f;
        Sprite("coin", AssetDatabase.LoadAssetAtPath<Sprite>("Assets/Art/Atlased/coin.png"), 3.5f, 1f);
        Sprite("banner", null, 6.4f, 1f).gameObject.AddComponent<BannerLoader>();

        var canvas = new GameObject("Canvas").AddComponent<Canvas>();
        canvas.renderMode = RenderMode.ScreenSpaceOverlay;
        var img = new GameObject("Button").AddComponent<Image>();
        img.transform.SetParent(canvas.transform, false);
        img.sprite = AssetDatabase.LoadAssetAtPath<Sprite>("Assets/Art/UI/button.png");
        var rt = img.rectTransform;
        rt.anchorMin = rt.anchorMax = rt.pivot = new Vector2(0.5f, 0);
        rt.anchoredPosition = new Vector2(0, 16);
        rt.sizeDelta = new Vector2(256, 128);

        Directory.CreateDirectory("Assets/Scenes");
        EditorSceneManager.SaveScene(scene, "Assets/Scenes/Main.unity");
        EditorBuildSettings.scenes = new[] { new EditorBuildSettingsScene("Assets/Scenes/Main.unity", true) };
        PlayerSettings.fullScreenMode = FullScreenMode.Windowed;
        PlayerSettings.defaultScreenWidth = 1280;
        PlayerSettings.defaultScreenHeight = 480;
        PlayerSettings.runInBackground = true;
        AssetDatabase.SaveAssets();
        Debug.Log("[sample] project created");
    }

    // The game's own, ordinary build script.
    public static void Build()
    {
        string name = System.Environment.GetEnvironmentVariable("SAMPLE_TARGET") ?? "linux";
        bool release = System.Environment.GetEnvironmentVariable("SAMPLE_RELEASE") == "1";
        string dir = release ? "BuildRelease" : "Build";
        var report = BuildPipeline.BuildPlayer(new BuildPlayerOptions
        {
            scenes = EditorBuildSettings.scenes.Select(s => s.path).ToArray(),
            locationPathName = name == "win" ? $"{dir}/Win/sample.exe" : name == "mac" ? $"{dir}/Mac/sample.app" : $"{dir}/Linux/sample.x86_64",
            target = name == "win" ? BuildTarget.StandaloneWindows64 : name == "mac" ? BuildTarget.StandaloneOSX : BuildTarget.StandaloneLinux64,
            options = release ? BuildOptions.None : BuildOptions.Development,
        });
        Debug.Log($"[sample] build result: {report.summary.result}; packer mode after build: {EditorSettings.spritePackerMode}; "
            + $"preloaded: {PlayerSettings.GetPreloadedAssets().Length}; generated folder exists: {AssetDatabase.IsValidFolder("Assets/LiveAssets.generated")}");
        EditorApplication.Exit(report.summary.result == UnityEditor.Build.Reporting.BuildResult.Succeeded ? 0 : 1);
    }
}
