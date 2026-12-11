using FMODUnity;
using UnityEngine;

// Ordinary game code: plays a one-shot by path every 1.5 seconds.
public class OkayPinger : MonoBehaviour
{
    float next = 1f;

    void Update()
    {
        if (Time.time < next) return;
        next = Time.time + 1.5f;
        try { RuntimeManager.PlayOneShot("event:/UI/Okay"); }
        catch (EventNotFoundException) { Debug.Log("[game] UI/Okay not available right now"); }
    }
}
