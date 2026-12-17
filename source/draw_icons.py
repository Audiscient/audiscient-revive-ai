"""Optional artwork refresh. Requires Pillow."""
import io
from pathlib import Path
from PIL import Image, ImageDraw
P=Path(__file__).resolve().parent
# Draw a simple blue shield with an intact record and a recovery check mark.
im=Image.new('RGBA',(256,256),(0,0,0,0));d=ImageDraw.Draw(im)
d.rounded_rectangle((8,8,248,248),radius=56,fill=(23,43,66,255))
d.polygon([(128,36),(209,65),(201,151),(182,185),(128,219),(74,185),(55,151),(47,65)],fill=(64,138,162,255))
d.rounded_rectangle((84,72,172,166),radius=11,fill=(239,248,248,255))
for y in (94,113,132):d.rounded_rectangle((98,y,155,y+6),radius=3,fill=(64,138,162,255))
d.ellipse((137,132,202,197),fill=(21,74,81,255),outline=(239,248,248,255),width=4)
d.line([(152,163),(164,175),(187,150)],fill=(244,255,249,255),width=9,joint='curve')

for i,size in enumerate((16,32,48,64,256),1):
 b=io.BytesIO();im.resize((size,size),Image.Resampling.LANCZOS).save(b,format='PNG');(P/'icons'/f'{size}.png').write_bytes(b.getvalue())
