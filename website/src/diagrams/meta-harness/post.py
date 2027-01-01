# Adapts Archify's dark SVG export for the site: two-way ends, borderless
# label pills, no legend or backdrop, a viewBox cropped to the drawing with
# 20px of air, and only the font subset in use.
#
#   archify finalize architecture candidate.json meta-harness.html --quality showcase
#   node <archify>/bin/export-svg.mjs meta-harness.html export.svg dark
#   python3 post.py export.svg meta-harness.svg
import copy
import sys
import xml.etree.ElementTree as ET

SVG = "http://www.w3.org/2000/svg"
ET.register_namespace("", SVG)
TWO_WAY = {"knowledge", "intent", "inference"}
# Code map drops into Crew two dot steps (40px) left of Archify's spread port:
# via routes land on the side midpoint, which Knowledge already holds.
CODE_MAP = ("M 401 124 L 401 171 Q 401 183 413 183 L 647 183 Q 659 183 659 195 L 659 242",
            "401,124;401,183;659,183;659,242")
LATIN = "U+0000-00FF"
VIEW = (-10, 14, 1146, 470)


def marker_id(ref):
    return ref.removeprefix("url(#").removesuffix(")")


def latin_fonts(css):
    kept, rest = [], css
    while "@font-face" in rest:
        head, _, tail = rest.partition("@font-face")
        body, _, rest = tail.partition("}")
        kept.append(head)
        if LATIN in body:
            kept.append("@font-face" + body + "}")
    return "".join(kept) + rest


src, out = sys.argv[1], sys.argv[2]
tree = ET.parse(src)
root = tree.getroot()
q = lambda tag: "{%s}%s" % (SVG, tag)

for child in list(root):
    if child.get("data-legend") is not None or child.get("fill") in ("#020617", "url(#grid)"):
        root.remove(child)
    elif child.tag == q("style"):
        child.text = latin_fonts(child.text or "")
root.attrib.pop("style", None)
root.set("viewBox", " ".join(map(str, VIEW)))
root.set("width", str(VIEW[2]))
root.set("height", str(VIEW[3]))

defs = root.find(q("defs"))
markers = {m.get("id"): m for m in defs.iter(q("marker"))}
for edge in root.iter(q("path")):
    eid = edge.get("data-edge-id")
    if eid in TWO_WAY:
        end = marker_id(edge.get("marker-end"))
        if end + "-start" not in markers:
            rev = copy.deepcopy(markers[end])
            rev.set("id", end + "-start")
            rev.set("orient", "auto-start-reverse")
            defs.append(rev)
            markers[end + "-start"] = rev
        edge.set("marker-start", "url(#%s-start)" % end)
    elif eid == "codemap":
        edge.set("data-composition-points", CODE_MAP[1])
# The crossover underlay that halos Code map moves with it.
for group in root.iter(q("g")):
    if group.find("%s[@data-edge-id='codemap']" % q("path")) is not None:
        for path in group.iter(q("path")):
            path.set("d", CODE_MAP[0])

ET.SubElement(root, q("style")).text = "g[data-edge-from]>rect.c-pill{stroke:none!important}"
tree.write(out, encoding="UTF-8", xml_declaration=True)
