"""Films a real browser as a phone-shaped video: a step title and one sentence on top, the app underneath.

Frames are taken by stepping, not by recording the screen, so the result is smooth however slow the machine is.
"""
import io
import json
import pathlib
import subprocess
import tempfile

from fontTools.ttLib import TTFont
from PIL import Image, ImageDraw, ImageFont

WIDTH, HEIGHT, BAND, FPS = 1080, 1920, 456, 30
VIEW = {"width": 400, "height": 542}
SCALE = WIDTH / VIEW["width"]


def ttf(path):
    font = TTFont(path)
    font.flavor = None
    out = pathlib.Path(tempfile.gettempdir()) / (pathlib.Path(path).stem + ".ttf")
    font.save(out)
    return str(out)


class Film:
    def __init__(self, story, out, theme):
        self.story, self.out, self.theme = story, pathlib.Path(out), theme
        self.out.mkdir(parents=True, exist_ok=True)
        self.bold, self.plain = ttf(theme["bold"]), ttf(theme["plain"])
        self.number, self.clock, self.timeline, self.files = 0, 0.0, [], []
        self.page = None
        self.steps = [s for s in story if not s.get("card")]

    def font(self, bold, size):
        font = ImageFont.truetype(self.bold if bold else self.plain, size)
        weight = self.theme.get("bold_weight" if bold else "plain_weight")
        if weight:
            font.set_variation_by_axes([weight])
        return font

    @staticmethod
    def wrap(draw, text, font, width):
        lines, line = [], ""
        for word in text.split():
            if draw.textlength(f"{line} {word}".strip(), font) > width:
                lines.append(line)
                line = word
            else:
                line = f"{line} {word}".strip()
        return lines + [line]

    def band(self, scene, index):
        t = self.theme
        image = Image.new("RGB", (WIDTH, BAND), t["back"])
        draw = ImageDraw.Draw(image)
        who = f"  ·  {scene['who']}" if scene.get("who") else ""
        draw.text((56, 38), f"Step {index} of {len(self.steps)}{who}", t["accent"], self.font(True, 38))
        y = 92
        for line in self.wrap(draw, scene["title"], self.font(True, 68), WIDTH - 112)[:2]:
            draw.text((56, y), line, t["ink"], self.font(True, 68))
            y += 76
        y += 22
        lines = self.wrap(draw, scene["text"], self.font(False, 45), WIDTH - 112)
        assert y + len(lines) * 58 <= BAND - 14, f"too long: {scene['title']}"
        for line in lines:
            draw.text((56, y), line, t["ink"], self.font(False, 45))
            y += 58
        draw.rectangle((0, BAND - 10, WIDTH, BAND), t["track"])
        draw.rectangle((0, BAND - 10, WIDTH * index // len(self.steps), BAND), t["accent"])
        return image.tobytes()

    def card(self, scene):
        t = self.theme
        image = Image.new("RGB", (WIDTH, HEIGHT), t["back"])
        draw = ImageDraw.Draw(image)
        y = 620
        for line in self.wrap(draw, scene["title"], self.font(True, 112), WIDTH - 144):
            draw.text((72, y), line, t["ink"], self.font(True, 112))
            y += 122
        draw.rectangle((72, y + 40, 252, y + 50), t["accent"])
        y += 96
        for part in scene["text"].split("\n"):
            for line in self.wrap(draw, part, self.font(False, 50), WIDTH - 144):
                draw.text((72, y), line, t["ink"], self.font(False, 50))
                y += 66
            y += 18
        return image

    # One scene, one file. The scene lasts at least as long as its sentence takes to say.
    def play(self, key, actions=None):
        scene = next(s for s in self.story if s["key"] == key)
        name = self.out / f"{len(self.files):02d}-{key}.mp4"
        part = name.with_suffix(".part.mp4")
        self.pipe = subprocess.Popen(["ffmpeg", "-y", "-loglevel", "error", "-f", "rawvideo", "-pix_fmt", "rgb24", "-s", f"{WIDTH}x{HEIGHT}", "-r", str(FPS), "-i", "-",
                                      "-c:v", "libx264", "-crf", "20", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-video_track_timescale", "15360", part], stdin=subprocess.PIPE)
        self.count = 0
        if scene.get("card"):
            self.frame = self.card(scene)
            self.top, self.view = b"", self.frame.tobytes()
        else:
            self.number += 1
            self.top = self.band(scene, self.number)
            self.look()
        self.emit(18)
        if actions:
            actions()
        need = max(scene.get("voice", 0) + 0.7, scene.get("least", 0))
        self.emit(max(24, round(need * FPS) - self.count))
        Image.frombytes("RGB", (WIDTH, HEIGHT), self.top + self.view).resize((540, 960)).save(name.with_suffix(".jpg"), quality=85)
        self.pipe.stdin.close()
        assert self.pipe.wait() == 0
        part.rename(name)
        self.timeline.append({"key": key, "start": round(self.clock, 3), "length": self.count / FPS})
        self.clock += self.count / FPS
        self.files.append(name)
        print(f"{key}: {self.count / FPS:.1f}s", flush=True)

    def finish(self, name):
        listing = self.out / "list.txt"
        listing.write_text("".join(f"file '{f.name}'\n" for f in self.files))
        subprocess.run(["ffmpeg", "-y", "-loglevel", "error", "-f", "concat", "-safe", "0", "-i", listing, "-c", "copy", "-movflags", "+faststart", self.out / name], check=True)
        (self.out / "timeline.json").write_text(json.dumps(self.timeline, indent=1))

    # What a person does.
    def emit(self, frames, view=None):
        data = self.top + (view or self.view)
        for _ in range(frames):
            self.pipe.stdin.write(data)
        self.count += frames

    def look(self):
        shot = self.page.screenshot(type="jpeg", quality=92, animations="disabled", caret="initial")
        self.frame = Image.open(io.BytesIO(shot)).convert("RGB")
        if self.frame.size != (WIDTH, HEIGHT - BAND):
            self.frame = self.frame.resize((WIDTH, HEIGHT - BAND))
        self.view = self.frame.tobytes()

    def wait(self, seconds):
        self.emit(round(seconds * FPS))

    def go(self, url, pause=0.6):
        self.page.goto(url)
        self.settle()
        self.wait(pause)

    def settle(self):
        self.page.wait_for_load_state("load")
        self.page.evaluate("document.fonts.ready.then(() => 1)")
        self.page.wait_for_timeout(120)
        self.look()

    def scroll(self, target, top=60):
        """Slides the page until the element is about `top` pixels below the page's own fixed header."""
        top += self.theme.get("sticky", 0)
        box = self.page.locator(target).first.bounding_box() if isinstance(target, str) else target.bounding_box()
        start = self.page.evaluate("scrollY")
        limit = self.page.evaluate("document.documentElement.scrollHeight - innerHeight")
        end = max(0, min(limit, start + box["y"] - top))
        steps = min(32, max(10, int(abs(end - start) / 14)))
        if abs(end - start) < 4:
            return
        for i in range(1, steps + 1):
            t = i / steps
            self.page.evaluate("y => window.scrollTo({top: y, behavior: 'instant'})", start + (end - start) * t * t * (3 - 2 * t))
            self.look()
            self.emit(1)
        self.emit(8)

    def scroll_quiet(self, target, top=300):
        """Moves the page before a scene starts, without filming it."""
        box = self.page.locator(target).first.bounding_box()
        self.page.evaluate("y => window.scrollBy({top: y, behavior: 'instant'})", box["y"] - top)

    def reach(self, item):
        box = item.bounding_box()
        if box["y"] < self.theme.get("sticky", 0) + 24 or box["y"] + box["height"] > VIEW["height"] - 30:
            self.scroll(item, 110)
            box = item.bounding_box()
        return box

    def ring(self, box, dx=None):
        x = (box["x"] + (dx if dx is not None else min(box["width"] / 2, 150))) * SCALE
        y = (box["y"] + box["height"] / 2) * SCALE
        base = self.frame
        for i in range(14):
            t = i / 13
            layer = Image.new("RGBA", (180, 180), (0, 0, 0, 0))
            draw = ImageDraw.Draw(layer)
            r = 74 - 34 * min(1, t * 1.6)
            draw.ellipse((90 - r, 90 - r, 90 + r, 90 + r), fill=self.theme["touch"] + (int(70 + 70 * t),), outline=(255, 255, 255, 230), width=5)
            image = base.copy()
            image.paste(layer, (round(x - 90), round(y - 90)), layer)
            self.emit(1, image.tobytes())
        self.emit(3, image.tobytes())

    def item(self, target):
        return self.page.locator(target).first if isinstance(target, str) else target.first

    def tap(self, target, opens=False, pause=0.7):
        item = self.item(target)
        self.ring(self.reach(item))
        if opens:
            with self.page.expect_navigation():
                item.click()
            self.settle()
        else:
            item.click()
            self.page.wait_for_timeout(150)
            self.look()
        self.wait(pause)

    def type(self, target, text, pause=0.35):
        item = self.item(target)
        self.ring(self.reach(item))
        item.fill("")
        item.focus()
        slow = len(text) <= 22
        for i in range(0, len(text), 1 if slow else 3):
            item.press_sequentially(text[i:i + (1 if slow else 3)])
            self.look()
            self.emit(2)
        self.wait(pause)

    def choose(self, target, label, pause=0.5):
        item = self.item(target)
        self.ring(self.reach(item))
        item.select_option(label=label)
        self.look()
        self.wait(pause)

    def attach(self, target, path, pause=0.6):
        item = self.item(target)
        self.ring(self.reach(item))
        item.set_input_files(path)
        self.look()
        self.wait(pause)
