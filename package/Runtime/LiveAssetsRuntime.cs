using System;
using System.Collections.Generic;
using System.IO;
using System.Security.Cryptography;
using UnityEngine;

namespace LiveAssets
{
    /// <summary>Public surface for game code that wants to know about live changes. Using it is optional.</summary>
    public static class Live
    {
        /// <summary>Raised on the main thread after a file was applied: (path relative to Assets, patched object).</summary>
        public static event Action<string, UnityEngine.Object> Reloaded;

        /// <summary>The folder being watched, or null when live assets are not active in this build.</summary>
        public static string Root { get; internal set; }

        /// <summary>Show a short on-screen note when an asset changes.</summary>
        public static bool ShowNotes = true;

        internal static void RaiseReloaded(string path, UnityEngine.Object obj)
        {
            try { Reloaded?.Invoke(path, obj); }
            catch (Exception e) { Debug.LogException(e); }
        }
    }

    /// <summary>
    /// Lets another module take files from the live folder (the FMOD bank module uses this).
    /// Handlers are only called in builds where live assets are active.
    /// </summary>
    public interface ILiveFileHandler
    {
        /// <summary>Called for files in the live folder that are not registered textures.</summary>
        bool Wants(string relativePath);

        /// <summary>Called when a wanted file is new or its content changed, once it has stopped changing.</summary>
        void Apply(string relativePath, byte[] bytes, string hash);

        /// <summary>Called every frame.</summary>
        void Tick();
    }

    /// <summary>
    /// Watches the live folder and patches changed files into the objects the build already loaded.
    /// Created automatically at startup; destroys itself when the build has no registry (release builds).
    /// </summary>
    public class LiveAssetsRuntime : MonoBehaviour
    {
        const float IdleScanInterval = 2f;     // safety net when no change notification arrives
        const float SettleDelay = 0.15f;       // a file must be unchanged this long before it is read

        struct Stamp { public long ticks, length; }

        class Pending { public Stamp stamp; public float since; }

        readonly Dictionary<string, LiveAssetRegistry.TextureEntry> textures =
            new Dictionary<string, LiveAssetRegistry.TextureEntry>(StringComparer.OrdinalIgnoreCase);
        readonly Dictionary<string, Stamp> seen = new Dictionary<string, Stamp>(StringComparer.OrdinalIgnoreCase);
        readonly Dictionary<string, string> appliedHash = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
        readonly Dictionary<string, Pending> pending = new Dictionary<string, Pending>(StringComparer.OrdinalIgnoreCase);
        readonly List<(string text, float until)> notes = new List<(string, float)>();
        static readonly List<ILiveFileHandler> handlers = new List<ILiveFileHandler>();

        internal static LiveAssetsRuntime Current { get; private set; }

        /// <summary>Adds a handler for a kind of file the core does not know. Safe to call before startup.</summary>
        public static void RegisterHandler(ILiveFileHandler handler)
        {
            if (!handlers.Contains(handler)) handlers.Add(handler);
        }

        // What the launcher reports about the shared folder (see ReadStatus). Field names match its status.json.
        [Serializable]
        class SyncStatus { public bool online, synced; public int pending, files; public string error; }

        const float StatusInterval = 0.5f;
        const double StatusMaxAge = 8;         // seconds; the launcher rewrites the file every 2 s while it runs

        string statusFile, statusText;
        Color statusColor;
        float nextStatus, statusSince;

        string root;
        FileSystemWatcher watcher;
        volatile bool dirty = true;
        float nextScan;
        int framesWaited;
        bool started;

        [RuntimeInitializeOnLoadMethod(RuntimeInitializeLoadType.BeforeSceneLoad)]
        static void Boot()
        {
            if (Application.isEditor) return;
            var go = new GameObject("[LiveAssets]") { hideFlags = HideFlags.HideAndDontSave };
            DontDestroyOnLoad(go);
            go.AddComponent<LiveAssetsRuntime>();
        }

        static string Arg(string name)
        {
            var a = Environment.GetCommandLineArgs();
            for (int i = 0; i < a.Length - 1; i++) if (a[i] == name) return a[i + 1];
            return null;
        }

        static string DefaultRoot()
        {
            // Beside the player: next to the .exe / .x86_64, or next to the .app bundle on macOS.
            var dir = Path.GetDirectoryName(Application.dataPath);
            if (Application.platform == RuntimePlatform.OSXPlayer) dir = Path.GetDirectoryName(dir);
            return Path.Combine(dir, "LiveAssets");
        }

        void Update()
        {
            if (!started)
            {
                var registry = LiveAssetRegistry.Instance;
                if (registry == null)
                {
                    if (++framesWaited > 5) Destroy(gameObject); // not a live-assets build
                    return;
                }
                Begin(registry);
            }

            float now = Time.realtimeSinceStartup;
            if (dirty || now >= nextScan || pending.Count > 0)
            {
                dirty = false;
                nextScan = now + IdleScanInterval;
                Scan(now);
            }
            if (statusFile != null && now >= nextStatus)
            {
                nextStatus = now + StatusInterval;
                ReadStatus(now);
            }
            foreach (var h in handlers)
            {
                try { h.Tick(); }
                catch (Exception e) { Debug.LogException(e); }
            }
        }

        void Begin(LiveAssetRegistry registry)
        {
            started = true;
            Current = this;
            foreach (var e in registry.textures)
            {
                if (e.texture == null) continue;
                textures[e.path] = e;
                appliedHash[e.path] = e.hash;
            }

            root = Arg("-liveassets") ?? Environment.GetEnvironmentVariable("LIVEASSETS_DIR") ?? DefaultRoot();
            root = Path.GetFullPath(root);
            Live.Root = root;
            statusFile = Arg("-liveassets-status") ?? Environment.GetEnvironmentVariable("LIVEASSETS_STATUS");
            try
            {
                Directory.CreateDirectory(root);
                watcher = new FileSystemWatcher(root) { IncludeSubdirectories = true };
                watcher.Changed += (s, e) => dirty = true;
                watcher.Created += (s, e) => dirty = true;
                watcher.Renamed += (s, e) => dirty = true;
                watcher.EnableRaisingEvents = true;
            }
            catch (Exception e)
            {
                Debug.Log($"[LiveAssets] change notifications unavailable ({e.Message}); checking every {IdleScanInterval} s instead");
            }
            Debug.Log($"[LiveAssets] watching {root} ({textures.Count} textures, {handlers.Count} extra handlers)");
            Note($"Live Assets: {textures.Count} textures, watching {root}");
        }

        void Scan(float now)
        {
            if (!Directory.Exists(root)) return;
            IEnumerable<string> files;
            try { files = Directory.EnumerateFiles(root, "*", SearchOption.AllDirectories); }
            catch (Exception) { return; }

            foreach (var file in files)
            {
                var rel = file.Substring(root.Length).TrimStart('/', '\\').Replace('\\', '/');
                if (!textures.ContainsKey(rel) && FindHandler(rel) == null) continue;

                Stamp stamp;
                try
                {
                    var info = new FileInfo(file);
                    stamp = new Stamp { ticks = info.LastWriteTimeUtc.Ticks, length = info.Length };
                }
                catch (Exception) { continue; }

                if (seen.TryGetValue(rel, out var old) && old.ticks == stamp.ticks && old.length == stamp.length) continue;

                // Wait until the file has stopped changing, so a half-written file is never read.
                if (!pending.TryGetValue(rel, out var p) || p.stamp.ticks != stamp.ticks || p.stamp.length != stamp.length)
                {
                    pending[rel] = new Pending { stamp = stamp, since = now };
                    continue;
                }
                if (now - p.since < SettleDelay) continue;

                pending.Remove(rel);
                if (TryApply(rel, file)) seen[rel] = stamp;
            }
        }

        bool TryApply(string rel, string file)
        {
            byte[] bytes;
            try { bytes = File.ReadAllBytes(file); }
            catch (IOException) { return false; }               // still locked by the writer: try again next scan
            catch (UnauthorizedAccessException) { return false; }

            string hash = Md5(bytes);
            if (appliedHash.TryGetValue(rel, out var have) && have == hash) return true; // same content as what is loaded

            if (!textures.ContainsKey(rel))
            {
                var handler = FindHandler(rel);
                if (handler == null) return true;
                appliedHash[rel] = hash;
                try { handler.Apply(rel, bytes, hash); }
                catch (Exception e) { Debug.LogException(e); }
                return true;
            }

            if (!LooksComplete(bytes))
            {
                Debug.Log($"[LiveAssets] {rel}: not a complete PNG or JPEG file; ignored");
                return true; // a later write changes the stamp and triggers another look
            }

            var entry = textures[rel];
            if (!entry.texture.LoadImage(bytes, false))
            {
                Debug.Log($"[LiveAssets] {rel}: could not be decoded");
                return true;
            }
            appliedHash[rel] = hash;
            Debug.Log($"[LiveAssets] updated {rel} ({entry.texture.width}x{entry.texture.height})");
            Note("Updated " + rel);
            Live.RaiseReloaded(rel, entry.texture);
            return true;
        }

        // The launcher that syncs the folder writes a small status file; show it, so someone who saved a
        // file can see whether it has reached everyone without leaving the game.
        void ReadStatus(float now)
        {
            string text;
            Color color;
            try
            {
                var info = new FileInfo(statusFile);
                if (!info.Exists || (DateTime.UtcNow - info.LastWriteTimeUtc).TotalSeconds > StatusMaxAge)
                {
                    text = "Launcher is not running: files are not being shared";
                    color = new Color(1f, 0.35f, 0.3f);
                }
                else
                {
                    var s = JsonUtility.FromJson<SyncStatus>(File.ReadAllText(statusFile));
                    if (s == null) return;
                    if (!s.online)
                    {
                        text = "Offline: changes are shared when the connection is back";
                        color = new Color(1f, 0.6f, 0.1f);
                    }
                    else if (!s.synced)
                    {
                        text = s.pending > 0 ? $"Sharing {s.pending} file{(s.pending == 1 ? "" : "s")}..." : "Sharing...";
                        color = new Color(1f, 0.9f, 0.2f);
                    }
                    else
                    {
                        text = "Shared folder is up to date";
                        color = new Color(0.3f, 0.9f, 0.4f);
                    }
                }
            }
            catch (Exception) { return; } // the file is being replaced right now: keep what is shown

            if (text != statusText) { statusText = text; statusColor = color; statusSince = now; }
        }

        static ILiveFileHandler FindHandler(string rel)
        {
            foreach (var h in handlers) if (h.Wants(rel)) return h;
            return null;
        }

        static bool LooksComplete(byte[] b)
        {
            if (b.Length >= 20 && b[0] == 0x89 && b[1] == 0x50 && b[2] == 0x4E && b[3] == 0x47)
            {
                // PNG: must end with the IEND chunk.
                int n = b.Length;
                return b[n - 8] == 0x49 && b[n - 7] == 0x45 && b[n - 6] == 0x4E && b[n - 5] == 0x44;
            }
            if (b.Length >= 4 && b[0] == 0xFF && b[1] == 0xD8)
            {
                // JPEG: end-of-image marker near the end (some writers append a little padding).
                for (int i = b.Length - 2; i >= Math.Max(2, b.Length - 64); i--)
                    if (b[i] == 0xFF && b[i + 1] == 0xD9) return true;
                return false;
            }
            return false;
        }

        static string Md5(byte[] bytes)
        {
            using (var md5 = MD5.Create())
                return BitConverter.ToString(md5.ComputeHash(bytes)).Replace("-", "").ToLowerInvariant();
        }

        internal void Note(string text)
        {
            notes.Add((text, Time.realtimeSinceStartup + 4f));
            if (notes.Count > 6) notes.RemoveAt(0);
        }

        void OnGUI()
        {
            if (!Live.ShowNotes) return;
            float now = Time.realtimeSinceStartup;
            if (statusText != null)
            {
                // A coloured square in the bottom-left corner; the words go away once "up to date" is old news.
                bool quiet = statusColor.g > 0.8f && statusColor.r < 0.5f && now - statusSince > 4f;
                var content = new GUIContent(statusText);
                var size = GUI.skin.box.CalcSize(content);
                float h = size.y, w = quiet ? h : size.x + h + 4;
                var r = new Rect(8, Screen.height - h - 8, w, h);
                GUI.Box(r, quiet ? GUIContent.none : content, new GUIStyle(GUI.skin.box) { alignment = TextAnchor.MiddleRight });
                var old = GUI.color;
                GUI.color = statusColor;
                GUI.DrawTexture(new Rect(r.x + 5, r.y + 5, h - 10, h - 10), Texture2D.whiteTexture);
                GUI.color = old;
            }
            if (notes.Count == 0) return;
            notes.RemoveAll(n => n.until < now);
            float y = 8;
            foreach (var n in notes)
            {
                var content = new GUIContent(n.text);
                var size = GUI.skin.box.CalcSize(content);
                GUI.Box(new Rect(8, y, size.x + 8, size.y), content);
                y += size.y + 2;
            }
        }

        void OnDestroy()
        {
            if (watcher != null) { watcher.EnableRaisingEvents = false; watcher.Dispose(); }
        }
    }
}
