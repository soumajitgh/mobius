"""Run with Pillow, fonttools brotli and rsvg-convert installed. Uses the repo's Geist font."""
from pathlib import Path
from subprocess import check_output
from PIL import Image,ImageDraw,ImageFont
from fontTools.ttLib import TTFont
from fontTools.varLib.instancer import instantiateVariableFont
from io import BytesIO
from functools import lru_cache
src=Path(__file__).resolve().parent
root=src.parents[1]
out=src.parent/'google-play'
(out/'phone').mkdir(parents=True,exist_ok=True)
ink='#131318'
paper='#fff8e8'
peach='#ff825f'
lime='#d1f98d'
lilac='#c4b3ff'
sky='#9edfff'
logo=Image.open(BytesIO(check_output([
 'rsvg-convert','-w','2048','-b',ink,str(src/'mobius.svg')
]))).convert('RGBA')
logo.resize((512,512),Image.Resampling.LANCZOS).save(out/'icon.png')
@lru_cache(None)
def face(w):
 f=TTFont(root/'server/internal/transport/web/assets/fonts/geist.woff2')
 f=instantiateVariableFont(f,{'wght':w})
 f.flavor=None
 b=BytesIO()
 f.save(b)
 return b.getvalue()
def word(im,txt,x,y,size,w=850,spacing=-.048,color=ink,center=False):
 f=ImageFont.truetype(BytesIO(face(w)),size)
 width=sum(f.getlength(c) for c in txt)+(len(txt)-1)*spacing*size
 if center:x-=width/2
 assert x>=0 and x+width<im.width,(txt,width)
 d=ImageDraw.Draw(im)
 for c in txt:
  d.text((round(x),y),c,font=f,fill=color,anchor='ls')
  x+=f.getlength(c)+spacing*size
def sparkle(d,x,y,r,c):
 d.polygon([(x,y-r),(x+r*.22,y-r*.22),(x+r,y),(x+r*.22,y+r*.22),(x,y+r),(x-r*.22,y+r*.22),(x-r,y),(x-r*.22,y-r*.22)],c)
def runner(im,x,y,k):
 # A running terminal, drawn on a 37 x 30 pixel grid.
 d=ImageDraw.Draw(im)
 def box(a,b,c,e,t=ink):
  d.rectangle((x+a*k,y+b*k,x+c*k-1,y+e*k-1),t)
 for i,j,l in [(2,6,9),(0,10,7),(4,14,9),(0,22,4),(20,28,29)]:box(i,j,l,j+1)
 for i,j in [(13,16),(11,18),(9,20),(7,19),(5,17),(20,16),(22,18),(24,20),(24,22),(24,24)]:box(i,j,i+4,j+4)
 for i,j in [(3,15),(25,23)]:
  box(i,j,i+7,j+5);box(i+1,j-1,i+5,j+6);box(i+1,j,i+5,j+4,paper);box(i+5,j+2,i+7,j+4,paper)
 box(12,1,30,18);box(10,3,32,16);box(11,2,31,17)
 box(12,4,30,15,paper);box(13,3,29,16,paper)
 box(13,5,29,14);box(14,4,28,15)
 for a,b in [(16,6),(18,8),(16,10)]:box(a,b,a+2,b+2,lime)
 box(21,11,26,12,lime)
 box(13,18,28,19)
 box(30,13,34,16);box(33,11,36,15);box(32,9,37,13);box(33,10,36,12,paper)
def lanes(im,accent):
 d=ImageDraw.Draw(im)
 for i in range(4):
  y=1320+i*58
  d.polygon([(0,y),(1080,y-410),(1080,y-378),(0,y+32)],accent)
 for x,y,r in [(53,609,32),(71,540,13),(1024,1460,32),(1007,1542,14),(62,1690,26)]:sparkle(d,x,y,r,ink)
def frame(im,name,width,top,cut=0):
 a=Image.open(src/'android'/f'{name}.png').convert('RGB')
 a=a.crop((0,cut,1080,2400))
 h=round(width*a.height/1080)
 a=a.resize((width,h),Image.Resampling.LANCZOS)
 x=(1080-width)//2
 d=ImageDraw.Draw(im)
 for p,c,s in [(18,ink,12),(18,ink,0),(10,'#47474d',0),(7,ink,0)]:
  d.rounded_rectangle((x-p+s,top-p+s,x+width+p+s,top+h+p+s),58+p,c)
 mask=Image.new('L',a.size)
 ImageDraw.Draw(mask).rounded_rectangle((0,0,width-1,h-1),58,255)
 im.paste(a,(x,top),mask)
cards=[
 ('hike','Code on the go.','Chat with coding agents from your phone.',peach,paper,650,0),
 ('code','Review the diff.','Ask your agent about a changed file.',lime,paper,650,0),
 ('harness','Pick your harness.','OpenCode, Codex or Claude Code.',lilac,paper,650,0),
 ('free','Bring your keys.','Choose a model from your provider.',sky,paper,650,0),
 ('providers','Bring your plan.','Draft PRs with your ChatGPT subscription.',peach,paper,650,0),
 ('monitor','Own your data.','Self-hosted. Fully open source.',paper,peach,650,0)]
for i,(name,title,sub,bg,accent,width,cut) in enumerate(cards,1):
 im=Image.new('RGB',(1080,1920),bg)
 lanes(im,accent)
 word(im,'mobius',67,110,68,800)
 runner(im,865,29,4)
 word(im,title,540,263,125 if i in (1,5,6) else 107,875,-.058,center=True)
 word(im,sub,540,344,46,540,-.025,center=True)
 frame(im,name,width,420,cut)
 im.save(out/'phone'/f'0{i}-{name}.png')
im=Image.new('RGB',(1024,500),peach)
d=ImageDraw.Draw(im)
for j in range(3):
 y=475+j*22
 d.polygon([(440,y),(1024,y-184),(1024,y-171),(440,y+13)],paper)
word(im,'mobius',74,103,50,800)
word(im,'Code on',67,237,114,900,-.065)
word(im,'the go.',67,342,114,900,-.065)
word(im,'Your coding agents, in your pocket.',74,411,29,570,-.024)
runner(im,566,86,10)
for x,y,r in [(582,87,27),(924,84,36),(959,141,15),(542,321,18)]:sparkle(d,x,y,r,ink)
im.save(out/'feature-graphic.png')
