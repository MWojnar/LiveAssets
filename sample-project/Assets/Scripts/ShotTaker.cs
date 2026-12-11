using System;
using System.Collections;
using System.IO;
using UnityEngine;

// Test aid: "-shots dir" saves a screenshot at 2 s and 6 s, then quits.
public class ShotTaker : MonoBehaviour
{
    IEnumerator Start()
    {
        var a = Environment.GetCommandLineArgs();
        string dir = null;
        for (int i = 0; i < a.Length - 1; i++) if (a[i] == "-shots") dir = a[i + 1];
        if (dir == null) yield break;
        Directory.CreateDirectory(dir);
        for (int i = 0; i < 2; i++)
        {
            yield return new WaitForSecondsRealtime(i == 0 ? 2f : 4f);
            yield return new WaitForEndOfFrame();
            ScreenCapture.CaptureScreenshot(Path.Combine(dir, $"shot{i}.png"));
            yield return null;
            yield return null;
            File.WriteAllText(Path.Combine(dir, $"shot{i}.done"), "");
        }
        yield return new WaitForSecondsRealtime(1f);
        Application.Quit();
    }
}
