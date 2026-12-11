using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Security.Cryptography;
using System.Text;
using UnityEditor;
using UnityEditor.Build;
using UnityEditor.Build.Reporting;
using UnityEngine;

namespace LiveAssets.Editor
{
    /// <summary>
    /// For development builds: finds the textures the game uses, records which file each came from in a
    /// generated registry asset, and ships that registry with the player. Everything is undone after the build.
    /// </summary>
    public class LiveAssetsBuild : IPreprocessBuildWithReport, IPostprocessBuildWithReport
    {
        const string GeneratedDir = "Assets/LiveAssets.generated";
        const string RegistryPath = GeneratedDir + "/LiveAssetRegistry.asset";
        const string StateFile = "Library/LiveAssets.buildstate";

        /// <summary>
        /// Scenes whose assets should be registered. Set this when building with a scene list that differs
        /// from the Build Settings list. When null, the enabled Build Settings scenes are used, or every
        /// scene in the project if that list is empty.
        /// </summary>
        public static string[] Scenes;

        static List<ManifestEntry> lastManifest;

        [Serializable] class ManifestEntry { public string path; public string hash; }
        [Serializable] class Manifest { public string unityVersion; public List<ManifestEntry> textures; public List<string> skipped; }

        public int callbackOrder => 100;

        public void OnPreprocessBuild(BuildReport report)
        {
            Cleanup();
            lastManifest = null;
            if ((report.summary.options & BuildOptions.Development) == 0) return;

            var skipped = new List<string>();
            var registry = ScriptableObject.CreateInstance<LiveAssetRegistry>();
            foreach (var path in CandidatePaths().OrderBy(p => p, StringComparer.Ordinal))
            {
                string reason = WhyNotLive(path);
                if (reason != null) { skipped.Add($"{path}: {reason}"); continue; }
                registry.textures.Add(new LiveAssetRegistry.TextureEntry
                {
                    path = path.Substring("Assets/".Length),
                    texture = AssetDatabase.LoadAssetAtPath<Texture2D>(path),
                    hash = Md5(File.ReadAllBytes(path)),
                });
            }

            Directory.CreateDirectory(GeneratedDir);
            AssetDatabase.CreateAsset(registry, RegistryPath);
            var preloaded = PlayerSettings.GetPreloadedAssets().Where(a => a != null).ToList();
            preloaded.Add(registry);
            PlayerSettings.SetPreloadedAssets(preloaded.ToArray());

            // Sprites packed into an atlas cannot be patched, so development builds leave them unpacked.
            File.WriteAllText(StateFile, ((int)EditorSettings.spritePackerMode).ToString());
            EditorSettings.spritePackerMode = SpritePackerMode.Disabled;
            AssetDatabase.SaveAssets();

            lastManifest = registry.textures.Select(t => new ManifestEntry { path = t.path, hash = t.hash }).ToList();
            lastSkipped = skipped;
            Debug.Log($"[LiveAssets] registered {registry.textures.Count} textures for live updates"
                + (skipped.Count > 0 ? $"; {skipped.Count} not live-updatable:\n  " + string.Join("\n  ", skipped) : ""));
        }

        static List<string> lastSkipped;

        public void OnPostprocessBuild(BuildReport report)
        {
            if (lastManifest != null)
            {
                // Beside the player: the list of files this build can take live, for the sync side to use.
                var dir = Path.GetDirectoryName(report.summary.outputPath);
                var manifest = new Manifest { unityVersion = Application.unityVersion, textures = lastManifest, skipped = lastSkipped };
                File.WriteAllText(Path.Combine(dir, "LiveAssets.manifest.json"), JsonUtility.ToJson(manifest, true));
            }
            Cleanup();
        }

        // A failed build never reaches the post-build step, so also tidy up when the editor next loads scripts.
        [InitializeOnLoadMethod]
        static void CleanupAfterFailedBuild()
        {
            EditorApplication.delayCall += () => { if (!BuildPipeline.isBuildingPlayer) Cleanup(); };
        }

        static void Cleanup()
        {
            if (File.Exists(StateFile))
            {
                if (int.TryParse(File.ReadAllText(StateFile), out int mode))
                    EditorSettings.spritePackerMode = (SpritePackerMode)mode;
                File.Delete(StateFile);
            }
            var preloaded = PlayerSettings.GetPreloadedAssets();
            var kept = preloaded.Where(a => a != null && !(a is LiveAssetRegistry)).ToArray();
            if (kept.Length != preloaded.Length) PlayerSettings.SetPreloadedAssets(kept);
            if (AssetDatabase.IsValidFolder(GeneratedDir)) AssetDatabase.DeleteAsset(GeneratedDir);
        }

        static IEnumerable<string> CandidatePaths()
        {
            var scenes = Scenes;
            if (scenes == null || scenes.Length == 0)
                scenes = EditorBuildSettings.scenes.Where(s => s.enabled).Select(s => s.path).ToArray();
            if (scenes.Length == 0)
                scenes = AssetDatabase.FindAssets("t:Scene", new[] { "Assets" }).Select(AssetDatabase.GUIDToAssetPath).ToArray();

            var paths = new HashSet<string>(AssetDatabase.GetDependencies(scenes, true));
            // Anything in a Resources folder ships too, along with whatever it references.
            var resources = AssetDatabase.FindAssets("", new[] { "Assets" })
                .Select(AssetDatabase.GUIDToAssetPath)
                .Where(p => p.Contains("/Resources/") && !AssetDatabase.IsValidFolder(p))
                .ToArray();
            paths.UnionWith(AssetDatabase.GetDependencies(resources, true));

            return paths.Where(p => p.StartsWith("Assets/", StringComparison.Ordinal)
                && !p.StartsWith(GeneratedDir, StringComparison.Ordinal)
                && AssetImporter.GetAtPath(p) is TextureImporter);
        }

        /// <summary>Null when the file can be patched at runtime, otherwise the reason it cannot.</summary>
        static string WhyNotLive(string path)
        {
            var importer = (TextureImporter)AssetImporter.GetAtPath(path);
            string ext = Path.GetExtension(path).ToLowerInvariant();
            if (ext != ".png" && ext != ".jpg" && ext != ".jpeg") return $"{ext} files cannot be decoded by a running game";
            if (importer.textureShape != TextureImporterShape.Texture2D) return "not a plain 2D texture";
            if (importer.textureType == TextureImporterType.NormalMap) return "normal maps are stored in a converted form";
            if (AssetDatabase.LoadAssetAtPath<Texture2D>(path) == null) return "no Texture2D in this asset";
            return null;
        }

        static string Md5(byte[] bytes)
        {
            using (var md5 = MD5.Create())
                return BitConverter.ToString(md5.ComputeHash(bytes)).Replace("-", "").ToLowerInvariant();
        }
    }
}
