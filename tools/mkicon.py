# Generate a branded SegGet app icon (lightning bolt on a purple->cyan gradient,
# rounded square) as a multi-size .ico. Pure PIL.
from PIL import Image, ImageDraw

def lerp(a, b, t): return tuple(int(a[i] + (b[i]-a[i])*t) for i in range(3))

C1 = (124, 92, 246)   # purple
C2 = (56, 189, 248)   # cyan

def make(size):
    S = size * 4  # supersample
    img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    # rounded-square gradient background (diagonal)
    bg = Image.new("RGB", (S, S))
    bd = ImageDraw.Draw(bg)
    for y in range(S):
        for x in range(0, S, 1):
            pass
    # faster diagonal gradient via per-row blend of horizontal endpoints
    for y in range(S):
        t_row = y / (S - 1)
        left = lerp(C1, C2, t_row * 0.5)
        right = lerp(C1, C2, 0.5 + t_row * 0.5)
        for x in range(S):
            bg.putpixel((x, y), lerp(left, right, x / (S - 1)))
    mask = Image.new("L", (S, S), 0)
    md = ImageDraw.Draw(mask)
    r = int(S * 0.22)
    md.rounded_rectangle([0, 0, S - 1, S - 1], radius=r, fill=255)
    img.paste(bg, (0, 0), mask)
    # lightning bolt
    d = ImageDraw.Draw(img)
    w, h = S, S
    bolt = [
        (0.56, 0.08), (0.30, 0.54), (0.46, 0.54),
        (0.40, 0.92), (0.70, 0.42), (0.52, 0.42),
    ]
    pts = [(x * w, y * h) for (x, y) in bolt]
    # soft shadow
    d.polygon([(x + S*0.012, y + S*0.012) for (x, y) in pts], fill=(10, 12, 20, 110))
    d.polygon(pts, fill=(255, 255, 255, 255))
    return img.resize((size, size), Image.LANCZOS)

sizes = [16, 24, 32, 48, 64, 128, 256]
imgs = [make(s) for s in sizes]
imgs[0].save(r"C:\dev\segget\icon.ico", format="ICO",
             sizes=[(s, s) for s in sizes], append_images=imgs[1:])
print("wrote C:\\dev\\segget\\icon.ico", sizes)
