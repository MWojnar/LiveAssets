using System;
using System.Collections;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Security.Cryptography;
using FMODUnity;
using UnityEngine;

namespace LiveAssets
{
    /// <summary>
    /// Replaces FMOD banks the game has loaded with newer .bank files from the live folder.
    /// A bank file is matched by name: "SFX.bank" replaces the bank the game loaded as "SFX".
    ///
    /// FMOD's RuntimeManager keeps its loaded banks in a private table. This reads and updates that table
    /// through reflection so the manager keeps working with the replaced bank. If a future FMOD version
    /// changes those internals, bank replacement switches itself off and says so in the log.
    /// </summary>
    public class FmodBankHandler : ILiveFileHandler
    {
        class Desired { public byte[] bytes; public string hash; public string path; }

        readonly Dictionary<string, Desired> files = new Dictionary<string, Desired>(StringComparer.OrdinalIgnoreCase); // by path
        bool filesChanged;
        string currentPlatformDir;
        readonly Dictionary<string, Desired> desired = new Dictionary<string, Desired>(StringComparer.OrdinalIgnoreCase);
        readonly Dictionary<string, string> loadedHash = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
        readonly Dictionary<string, FMOD.Studio.Bank> ours = new Dictionary<string, FMOD.Studio.Bank>(StringComparer.OrdinalIgnoreCase);
        readonly Dictionary<string, string> builtInHash = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
        readonly HashSet<string> failed = new HashSet<string>();

        PropertyInfo instanceProp;
        FieldInfo banksField, bankField, platformField;
        bool reflectionReady, reflectionBroken;
        HashSet<string> otherPlatformDirs;
        float nextCheck;

        [RuntimeInitializeOnLoadMethod(RuntimeInitializeLoadType.SubsystemRegistration)]
        static void Register()
        {
            LiveAssetsRuntime.RegisterHandler(new FmodBankHandler());
        }

        public bool Wants(string rel)
        {
            return rel.EndsWith(".bank", StringComparison.OrdinalIgnoreCase);
        }

        public void Apply(string rel, byte[] bytes, string hash)
        {
            files[rel] = new Desired { bytes = bytes, hash = hash, path = rel };
            filesChanged = true;
            nextCheck = 0;
        }

        // FMOD Studio writes one folder per platform (Desktop, Mobile, ...), each with the same bank names.
        // Pick one file per bank name: never from another platform's folder, preferably from this platform's.
        void ChooseFiles()
        {
            filesChanged = false;
            desired.Clear();
            foreach (var f in files.Values)
            {
                var parts = f.path.Split('/');
                bool other = false, mine = false;
                for (int i = 0; i < parts.Length - 1; i++)
                {
                    if (otherPlatformDirs.Contains(parts[i])) other = true;
                    if (currentPlatformDir != null && string.Equals(parts[i], currentPlatformDir, StringComparison.OrdinalIgnoreCase)) mine = true;
                }
                if (other) continue;
                string name = parts[parts.Length - 1];
                name = name.Substring(0, name.Length - ".bank".Length);
                if (!desired.ContainsKey(name) || mine) desired[name] = f;
            }
        }

        public void Tick()
        {
            if (LiveAssetsRuntime.Current == null || reflectionBroken) return;
            if (!RuntimeManager.IsInitialized) return;
            if (otherPlatformDirs == null) { FindPlatformDirs(); filesChanged = true; }
            if (filesChanged) ChooseFiles();
            if (desired.Count == 0) return;
            float now = Time.realtimeSinceStartup;
            if (now < nextCheck) return;
            nextCheck = now + 0.1f;

            var table = BankTable();
            if (table == null) return;

            // Collect first: the table is modified while replacing.
            List<(string name, object boxed)> work = null;
            foreach (DictionaryEntry entry in table)
            {
                string name = (string)entry.Key;
                if (!desired.TryGetValue(name, out var want)) continue;
                if (failed.Contains(name + want.hash)) continue;
                var current = (FMOD.Studio.Bank)bankField.GetValue(entry.Value);
                bool isOurs = ours.TryGetValue(name, out var mine) && mine.handle == current.handle;
                if (isOurs && loadedHash.TryGetValue(name, out var h) && h == want.hash) continue;
                if (!isOurs && SameAsBuiltIn(name, want.hash)) continue;
                (work ?? (work = new List<(string, object)>())).Add((name, entry.Value));
            }
            if (work == null) return;
            foreach (var (name, boxed) in work) Replace(table, name, boxed, desired[name]);
        }

        void Replace(IDictionary table, string name, object boxed, Desired want)
        {
            var studio = RuntimeManager.StudioSystem;
            var old = (FMOD.Studio.Bank)bankField.GetValue(boxed);

            // Remember what has to be restored once the new bank is in.
            old.getSampleLoadingState(out var sampleState);
            bool wantSamples = sampleState == FMOD.Studio.LOADING_STATE.LOADED || sampleState == FMOD.Studio.LOADING_STATE.LOADING;
            var playing = new List<StudioEventEmitter>();
            foreach (var emitter in UnityEngine.Object.FindObjectsByType<StudioEventEmitter>(FindObjectsSortMode.None))
                if (emitter.IsPlaying()) playing.Add(emitter);

            old.unload();
            studio.flushCommands();
            // Loaded from memory so the file in the live folder is never held open.
            var result = studio.loadBankMemory(want.bytes, FMOD.Studio.LOAD_BANK_FLAGS.NORMAL, out var fresh);
            if (result != FMOD.RESULT.OK)
            {
                failed.Add(name + want.hash);
                Debug.Log($"[LiveAssets] {want.path}: FMOD could not load it ({result}); putting the built-in bank back");
                var back = studio.loadBankFile(BuiltInPath(name), FMOD.Studio.LOAD_BANK_FLAGS.NORMAL, out fresh);
                if (back != FMOD.RESULT.OK) { Debug.Log($"[LiveAssets] bank {name}: built-in bank could not be restored ({back})"); return; }
                ours.Remove(name);
                loadedHash.Remove(name);
            }
            else
            {
                ours[name] = fresh;
                loadedHash[name] = want.hash;
            }
            if (wantSamples) fresh.loadSampleData();
            studio.flushCommands();

            bankField.SetValue(boxed, fresh);   // boxed copy of the manager's entry; keeps its reference count
            table[name] = boxed;

            if (result != FMOD.RESULT.OK) return;

            // Emitters whose event lived in the replaced bank have stopped; start them again.
            int restarted = 0;
            foreach (var emitter in playing)
                if (emitter != null && !emitter.IsPlaying()) { emitter.Play(); restarted++; }

            Debug.Log($"[LiveAssets] replaced FMOD bank {name} from {want.path}" + (restarted > 0 ? $" (restarted {restarted} emitters)" : ""));
            LiveAssetsRuntime.Current.Note("Updated " + want.path);
            Live.RaiseReloaded(want.path, null);
        }

        // ---- the bank the build shipped with ----

        static string BuiltInPath(string name)
        {
            string sub = Settings.Instance.TargetSubFolder;
            string dir = string.IsNullOrEmpty(sub) ? Application.streamingAssetsPath : Path.Combine(Application.streamingAssetsPath, sub);
            return Path.Combine(dir, name + ".bank");
        }

        bool SameAsBuiltIn(string name, string hash)
        {
            if (!builtInHash.TryGetValue(name, out var builtIn))
            {
                builtIn = "";
                try
                {
                    string path = BuiltInPath(name);
                    if (File.Exists(path))
                        using (var md5 = MD5.Create())
                        using (var stream = File.OpenRead(path))
                            builtIn = BitConverter.ToString(md5.ComputeHash(stream)).Replace("-", "").ToLowerInvariant();
                }
                catch (Exception) { }
                builtInHash[name] = builtIn;
            }
            return builtIn == hash;
        }

        // ---- access to RuntimeManager's private bank table ----

        IDictionary BankTable()
        {
            try
            {
                if (!reflectionReady)
                {
                    const BindingFlags any = BindingFlags.Instance | BindingFlags.Static | BindingFlags.Public | BindingFlags.NonPublic;
                    var type = typeof(RuntimeManager);
                    instanceProp = type.GetProperty("Instance", any);
                    banksField = type.GetField("loadedBanks", any);
                    platformField = type.GetField("currentPlatform", any);
                    var entryType = banksField?.FieldType.GetGenericArguments()[1];
                    bankField = entryType?.GetField("Bank", any);
                    if (instanceProp == null || banksField == null || bankField == null)
                        throw new MissingMemberException("RuntimeManager's bank table was not found");
                    reflectionReady = true;
                }
                return (IDictionary)banksField.GetValue(instanceProp.GetValue(null));
            }
            catch (Exception e)
            {
                reflectionBroken = true;
                Debug.Log($"[LiveAssets] FMOD bank replacement is off: this FMOD version's internals are not what was expected ({e.Message})");
                return null;
            }
        }

        void FindPlatformDirs()
        {
            otherPlatformDirs = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
            try
            {
                BankTable();
                if (platformField == null) return;
                var current = platformField.GetValue(instanceProp.GetValue(null)) as Platform;
                if (current == null) return;
                currentPlatformDir = current.BuildDirectory;
                foreach (var p in Settings.Instance.Platforms)
                    if (p != null && !string.IsNullOrEmpty(p.BuildDirectory) && p.BuildDirectory != current.BuildDirectory)
                        otherPlatformDirs.Add(p.BuildDirectory);
            }
            catch (Exception) { }
        }
    }
}
