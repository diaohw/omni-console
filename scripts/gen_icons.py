from PIL import Image, ImageDraw
import os

d = r"E:\Workspace\omni-console\desktop\src-tauri\icons"
os.makedirs(d, exist_ok=True)


def make_icon(size):
    img = Image.new("RGBA", (size, size), (0, 82, 217, 255))
    draw = ImageDraw.Draw(img)
    m = size // 8
    draw.rounded_rectangle([m, m, size - m, size - m], radius=size // 8, fill=(255, 255, 255, 255))
    draw.ellipse([size // 3, size // 3, size * 2 // 3, size * 2 // 3], fill=(0, 82, 217, 255))
    return img


make_icon(512).save(os.path.join(d, "icon.png"))
make_icon(32).save(os.path.join(d, "32x32.png"))
make_icon(128).save(os.path.join(d, "128x128.png"))
make_icon(256).save(os.path.join(d, "128x128@2x.png"))
make_icon(256).save(os.path.join(d, "icon.ico"), sizes=[(16, 16), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)])
print("icons generated:", os.listdir(d))
