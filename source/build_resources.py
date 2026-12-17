"""Rebuild both application resource objects offline with standard Python 3."""
import struct
from pathlib import Path
P=Path(__file__).resolve().parent
pack=struct.pack
manifest=b'''<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
 <assemblyIdentity type="win32" name="CodexRecovery.LocalDesktop" version="3.29.1.0" processorArchitecture="amd64"/>
  <description>Audiscient Revive AI - Local recovery for Codex</description>
  <dependency><dependentAssembly><assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/></dependentAssembly></dependency>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3"><security><requestedPrivileges><requestedExecutionLevel level="asInvoker" uiAccess="false"/></requestedPrivileges></security></trustInfo>
  <application xmlns="urn:schemas-microsoft-com:asm.v3"><windowsSettings><dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true</dpiAware></windowsSettings></application>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1"><application><supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/></application></compatibility>
</assembly>'''
# RT_VERSION is shared by the GUI and console. Each node starts at a
# DWORD boundary. String value lengths count UTF-16 code units, binary
# lengths count bytes, and node lengths exclude any parent's padding.
def align4(data):
    return data + bytes(-len(data) % 4)

def wide(text):
    return (text + "\0").encode("utf-16le")

def vs_node(key, value=b"", children=(), text=True):
    head = align4(bytes(6) + wide(key))
    data = head + value
    for child in children:
        data = align4(data) + child
    size = len(value) // 2 if text else len(value)
    return pack("<HHH", len(data), size, int(text)) + data[6:]

def version_info():
    name = "Audiscient Revive AI"
    version = manifest.split(b'<assemblyIdentity ', 1)[1].split(b'version="')[1].split(b'"')[0].decode("ascii")
    a, b, c, d = map(int, version.split("."))
    ms, ls = (a << 16) | b, (c << 16) | d
    # VS_FIXEDFILEINFO, pre-release, Windows NT, application.
    fixed = pack("<13I", 0xFEEF04BD, 0x10000, ms, ls, ms, ls,
                 0x3F, 0x2, 0x40004, 1, 0, 0, 0)
    fields = {
        "FileDescription": name,
        "FileVersion": version,
        "InternalName": name.replace(" ", ""),
        "LegalCopyright": "Copyright © 2026 Brandon Belong",
        "ProductName": name,
        "ProductVersion": f"{a}.{b}.{c}",
    }
    table = vs_node("040904B0", children=[
        vs_node(key, wide(value)) for key, value in fields.items()
    ])
    pair = vs_node("Translation", pack("<HH", 0x409, 1200), text=False)
    return vs_node("VS_VERSION_INFO", fixed, [
        vs_node("StringFileInfo", children=[table]),
        vs_node("VarFileInfo", children=[pair]),
    ], text=False)

icons={i:(s,(P/'icons'/f'{s}.png').read_bytes()) for i,s in enumerate((16,32,48,64,256),1)}
group=pack('<HHH',0,1,len(icons))
for i,(s,b) in icons.items():group+=pack('<BBBBHHIH',s%256,s%256,0,0,1,32,len(b),i)
for arch,machine,reloc in [('amd64',0x8664,3),('arm64',0xaa64,2)]:
 manifest=manifest.replace(b'processorArchitecture="amd64"',('processorArchitecture="'+arch+'"').encode('ascii'))
 resources={3:{i:b for i,(s,b) in icons.items()},14:{101:group},16:{1:version_info()},24:{1:manifest}}
 # PE resource directory tree, offsets relative to .rsrc, data RVAs relocated by Go's PE linker.
 sec=bytearray(); relocs=[]
 def reserve(n):p=len(sec);sec.extend(b'\0'*n);return p
 def put(off,fmt,*values):struct.pack_into(fmt,sec,off,*values)
 def align():sec.extend(b'\0'*((-len(sec))%4))
 def directory(items):
  off=reserve(16+8*len(items));put(off,'<IIHHHH',0,0,0,0,0,len(items))
  for k,(id,val) in enumerate(sorted(items.items())):
   p=off+16+k*8
   if isinstance(val,dict): dest=directory(val)|0x80000000
   else:
    # Name level contains a single language directory.
    dest=val
   put(p,'<II',id,dest)
  return off
 # Build recursively with explicit three levels.
 root=reserve(16+8*len(resources));put(root,'<IIHHHH',0,0,0,0,0,len(resources))
 for ti,(typ,names) in enumerate(sorted(resources.items())):
  t=reserve(16+8*len(names));put(t,'<IIHHHH',0,0,0,0,0,len(names));put(root+16+ti*8,'<II',typ,t|0x80000000)
  for ni,(name,payload) in enumerate(sorted(names.items())):
   lang=reserve(24);put(lang,'<IIHHHH',0,0,0,0,0,1);put(t+16+ni*8,'<II',name,lang|0x80000000)
   entry=reserve(16);put(lang+16,'<II',1033,entry);align();data=len(sec);sec.extend(payload);align();put(entry,'<IIII',data,len(payload),0,0);relocs.append(entry)
 raw=60;relptr=raw+len(sec);symptr=relptr+10*len(relocs)
 header=pack('<HHIIIHH',machine,1,0,symptr,1,0,0)
 section=pack('<8sIIIIIIHHI',b'.rsrc\0\0\0',0,0,len(sec),raw,relptr,0,len(relocs),0,0x40300040)
 rel=b''.join(pack('<IIH',off,0,reloc) for off in relocs)
 sym=pack('<8sIhHBB',b'.rsrc\0\0\0',0,1,0,3,0)
 (P/f'resources_windows_{arch}.syso').write_bytes(header+section+sec+rel+sym+pack('<I',4))
