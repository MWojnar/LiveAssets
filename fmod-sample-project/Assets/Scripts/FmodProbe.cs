using System;
using System.Collections;
using System.Runtime.InteropServices;
using FMODUnity;
using UnityEngine;

// Test aid: turns the volume down, logs what is audible twice a second, quits after "-quitafter <seconds>".
public class FmodProbe : MonoBehaviour
{
    public StudioEventEmitter emitter;

    IEnumerator Start()
    {
        float quitAfter = 0;
        var a = Environment.GetCommandLineArgs();
        for (int i = 0; i < a.Length - 1; i++) if (a[i] == "-quitafter") quitAfter = float.Parse(a[i + 1]);

        while (!RuntimeManager.HaveAllBanksLoaded) yield return null;
        var core = RuntimeManager.CoreSystem;
        core.getSoftwareFormat(out int rate, out _, out _);
        core.createDSPByType(FMOD.DSP_TYPE.FFT, out var fft);
        fft.setParameterInt((int)FMOD.DSP_FFT.WINDOWSIZE, 4096);
        core.getMasterChannelGroup(out var master);
        master.addDSP(FMOD.CHANNELCONTROL_DSP_INDEX.HEAD, fft);
        if (RuntimeManager.StudioSystem.getBus("bus:/", out var bus) == FMOD.RESULT.OK) bus.setVolume(0.05f);
        Debug.Log("[probe] started");

        float t0 = Time.realtimeSinceStartup, nextLog = 0, toneBest = 0;
        while (quitAfter <= 0 || Time.realtimeSinceStartup - t0 < quitAfter)
        {
            yield return null;
            if (fft.getParameterData((int)FMOD.DSP_FFT.SPECTRUMDATA, out IntPtr data, out _) == FMOD.RESULT.OK)
            {
                var p = (FMOD.DSP_PARAMETER_FFT)Marshal.PtrToStructure(data, typeof(FMOD.DSP_PARAMETER_FFT));
                if (p.numchannels > 0 && p.length > 0)
                {
                    var spec = p.spectrum[0];
                    float hzPerBin = rate / (float)spec.Length; // FMOD returns as many bins as the window size
                    int k = Mathf.RoundToInt(1000f / hzPerBin);
                    // How far the 1 kHz bin stands above its neighbourhood: about 1 for noise, large for a pure tone.
                    float tone = 0, around = 1e-12f; int n = 0;
                    for (int i = k - 40; i <= k + 40; i++)
                    {
                        if (i < 1 || i >= spec.Length) continue;
                        if (Math.Abs(i - k) <= 2) tone = Mathf.Max(tone, spec[i]);
                        else if (Math.Abs(i - k) > 6) { around += spec[i]; n++; }
                    }
                    toneBest = Mathf.Max(toneBest, tone / (around / Mathf.Max(n, 1)));
                }
            }
            if (Time.realtimeSinceStartup >= nextLog)
            {
                nextLog = Time.realtimeSinceStartup + 0.5f;
                Debug.Log($"[probe] t={Time.realtimeSinceStartup - t0:F1} emitterPlaying={emitter != null && emitter.IsPlaying()} 1 kHz stands out by x{toneBest:F0}");
                toneBest = 0;
            }
        }
        Application.Quit();
    }
}
