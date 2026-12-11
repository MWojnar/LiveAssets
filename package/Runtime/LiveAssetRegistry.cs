using System;
using System.Collections.Generic;
using UnityEngine;

namespace LiveAssets
{
    /// <summary>
    /// Generated during a development build: maps each source file to the asset object the build made from it.
    /// It is added to the player's preloaded assets for that build only, so release builds carry nothing.
    /// </summary>
    public class LiveAssetRegistry : ScriptableObject
    {
        [Serializable]
        public class TextureEntry
        {
            public string path;        // relative to the project's Assets folder, forward slashes
            public Texture2D texture;
            public string hash;        // MD5 of the source file the build was made from
        }

        public List<TextureEntry> textures = new List<TextureEntry>();

        internal static LiveAssetRegistry Instance { get; private set; }

        void OnEnable()
        {
#if !UNITY_EDITOR
            Instance = this;
#endif
        }
    }
}
