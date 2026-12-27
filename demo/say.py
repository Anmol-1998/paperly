"""Reads story.json aloud: one wav per scene, and writes each length back into the story.

Usage: python say.py story.json out-folder voice-folder   (needs "sherpa-onnx<2", soundfile, numpy)
"""
import json, pathlib, sys
import numpy as np, sherpa_onnx, soundfile as sf
d = sys.argv[3]  # the unpacked folder vits-piper-en_US-ljspeech-high from the sherpa-onnx releases (public-domain voice)
tts = sherpa_onnx.OfflineTts(sherpa_onnx.OfflineTtsConfig(model=sherpa_onnx.OfflineTtsModelConfig(vits=sherpa_onnx.OfflineTtsVitsModelConfig(model=f"{d}/en_US-ljspeech-high.onnx", tokens=f"{d}/tokens.txt", data_dir=f"{d}/espeak-ng-data"), num_threads=2)))
story, out = pathlib.Path(sys.argv[1]), pathlib.Path(sys.argv[2]); out.mkdir(parents=True, exist_ok=True)
scenes = json.loads(story.read_text())
for s in scenes:
    a = tts.generate(s["say"], sid=0, speed=0.97)
    x = np.array(a.samples); x = x / max(1e-6, abs(x).max()) * 0.85
    sf.write(out / f"{s['key']}.wav", x, a.sample_rate); s["voice"] = round(len(x) / a.sample_rate, 2)
story.write_text("[\n" + ",\n".join(" " + json.dumps(s, ensure_ascii=False) for s in scenes) + "\n]\n")
print(sum(s["voice"] for s in scenes), [s["voice"] for s in scenes])
