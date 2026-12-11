using UnityEngine;

// Ordinary game code: loads a sprite by name at runtime.
public class BannerLoader : MonoBehaviour
{
    void Start() { GetComponent<SpriteRenderer>().sprite = Resources.Load<Sprite>("Loaded/banner"); }
}
