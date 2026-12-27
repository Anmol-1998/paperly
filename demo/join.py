"""Adds the voice to the silent film. Usage: python join.py film-folder voice-folder result.mp4"""
import json
import pathlib
import subprocess
import sys

import numpy as np
import soundfile as sf

film, voice, result = map(pathlib.Path, sys.argv[1:])
timeline = json.loads((film / "timeline.json").read_text())
rate = sf.info(voice / f"{timeline[0]['key']}.wav").samplerate
track = np.zeros(int((timeline[-1]["start"] + timeline[-1]["length"]) * rate) + 1, dtype=np.float32)
for scene in timeline:
    sound, _ = sf.read(voice / f"{scene['key']}.wav", dtype="float32")
    at = int((scene["start"] + 0.35) * rate)
    assert len(sound) / rate + 0.35 <= scene["length"] + 0.01, scene
    track[at:at + len(sound)] = sound[:len(track) - at]
sf.write(film / "voice.wav", track, rate)
subprocess.run(["ffmpeg", "-y", "-loglevel", "error", "-i", film / "silent.mp4", "-i", film / "voice.wav", "-map", "0:v", "-map", "1:a", "-c:v", "copy",
                "-af", "loudnorm=I=-16:TP=-1.5", "-ar", "48000", "-c:a", "aac", "-b:a", "128k", "-movflags", "+faststart", result], check=True)
