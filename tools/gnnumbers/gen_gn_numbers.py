#!/usr/bin/env python3
"""Generate internal/db/gn_numbers.csv — the traditional (gazetted) GN number
for each GN division, e.g. "645" for Thalkotuwa (LIFe code 2-1-12-200).

Why: our division list (internal/db/divisions.sql) comes from the Ministry of
Home Affairs LIFe-code system, whose codes (2-1-12-200) are not the numbers
officers actually use. The Survey Department's GN boundary layer
(NSDI, gisapps.nsdi.gov.lk) carries the gazetted GN number (`gnd_no_gazetted`)
and the census GN number (`gnd_no_census`) for each division. A GeoJSON
mirror of that layer is published at
https://github.com/itscharukadeshan/map_srilanka_data (v1/administrative/gn_division).

Usage:
  git clone --depth 1 https://github.com/itscharukadeshan/map_srilanka_data /tmp/nsdi
  python3 tools/gnnumbers/gen_gn_numbers.py /tmp/nsdi [report.csv]

Matching (each NSDI row is used at most once, best score first):
  1. same LIFe/admin code and a similar name (English or Sinhala)
  2. same name (spelling-normalised, or identical Sinhala) in the same DS
  3. same name anywhere in the same district, if unambiguous
     (covers DS divisions created after the 2017 survey layer, e.g. Norwood)
  4. fuzzy name (>=0.85) in the same DS, or (>=0.90) in the district if unambiguous
The gazetted number is preferred; the census number is the fallback.
Unmatched divisions get no number; officers can enter one in Settings.
"""
import collections, csv, difflib, json, re, sys
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
SQL = REPO / "internal/db/divisions.sql"
OUT = REPO / "internal/db/gn_numbers.csv"


def load_nsdi(root: Path):
    rows = {}
    for p in sorted((root / "v1/administrative/gn_division").rglob("*.geojson")):
        # per-GN files and per-DS rollups overlap; rows are de-duplicated below
        # (a few rollups sit under the wrong DS name, but each feature carries
        # its own DS/GN properties, so that does not matter here)
        for f in json.loads(p.read_text(encoding="utf-8")).get("features", []):
            pr = {k: ("" if v is None else str(v)) for k, v in f["properties"].items()}
            rows[(pr.get("admin_code"), pr.get("gnd_name"), pr.get("ds_division_name"))] = pr
    return list(rows.values())


def load_ours():
    sql = SQL.read_text(encoding="utf-8")
    q = r"((?:[^']|'')*)"
    pat = rf"\('gn_([^']*)','([^']*)','([^']*)','{q}','{q}','{q}'\)"
    return re.findall(pat, sql)


def ph(s):  # spelling-normalised English name
    s = re.sub(r"[^a-z0-9 ]", " ", s.lower())
    s = " ".join(sorted(s.split()))
    for a, b in [("th", "t"), ("dh", "d"), ("w", "v"), ("oo", "u"), ("ee", "i"), ("aa", "a"),
                 ("ou", "u"), ("y", "i"), ("ch", "c"), ("sh", "s"), ("k", "c")]:
        s = s.replace(a, b)
    return re.sub(r"(.)\1+", r"\1", s).replace(" ", "")


def si(s):
    return re.sub(r"[\s‍‌/.,()-]", "", s or "")


def clean_no(x):
    n = (x.get("gnd_no_gazetted", "").strip() or x.get("gnd_no_census", "").strip())
    n = re.sub(r"\s+", " ", n)
    n = re.sub(r"\s*/\s*", "/", n)                 # "SP / 99A" -> "SP/99A"
    n = re.sub(r"(\d)\s+([A-Za-z])\b", r"\1\2", n)  # "318 E" -> "318E"
    n = re.sub(r"^([A-Za-z]+)\s*(\d)", r"\1 \2", n)  # "J212" -> "J 212"
    return n if re.search(r"[1-9]", n) else ""


def code(x):
    try:
        return (int(x["province_code"]), int(x["district_code"]),
                int(x["ds_division_code"]), int(x["gnd_code"]))
    except (KeyError, ValueError):
        return None


def main():
    src = []
    for x in load_nsdi(Path(sys.argv[1])):
        x["no"], x["c"] = clean_no(x), code(x)
        if x["no"] and x["c"]:
            x["ph"], x["si"] = ph(x.get("gnd_name", "")), si(x.get("gnd_name_gazetted", ""))
            src.append(x)
    bydist = collections.defaultdict(list)
    for i, x in enumerate(src):
        x["i"] = i
        bydist[x["c"][:2]].append(x)
    ours = load_ours()

    def sim(a, b):
        m = difflib.SequenceMatcher(None, a, b)
        return m.ratio() if m.real_quick_ratio() >= 0.6 and m.quick_ratio() >= 0.6 else 0

    cands = []
    for life, _ds, _c, en, sin, _ta in ours:
        p, d, dsc, g = map(int, life.split("-"))
        oph, osi = ph(en), si(sin)
        for x in bydist.get((p, d), []):
            s_en = 1.0 if x["ph"] == oph else sim(oph, x["ph"])
            s_si = 1.0 if (osi and x["si"] == osi) else (sim(osi, x["si"]) if osi and x["si"] else 0)
            s = max(s_en, s_si)
            same_ds = x["c"][2] == dsc
            if x["c"] == (p, d, dsc, g) and s >= 0.6:
                cands.append((3 + s, life, x["i"], "code+name"))
            elif s >= 0.999:
                cands.append(((2.5 if same_ds else 2) + s, life, x["i"], "name" if same_ds else "name(district)"))
            elif s >= 0.85 and same_ds:
                cands.append((1.5 + s, life, x["i"], "fuzzy"))
            elif s >= 0.9:
                cands.append((1 + s, life, x["i"], "fuzzy(district)"))
    cands.sort(reverse=True)
    per = collections.defaultdict(list)
    for c in cands:
        per[c[1]].append(c)
    used, res = set(), {}
    for sc, life, i, m in cands:
        if life in res or i in used:
            continue
        if m.endswith("(district)"):
            alts = [a for a in per[life] if a[2] not in used]
            if len(alts) > 1 and alts[1][0] >= sc - 0.02:
                continue  # ambiguous name within the district
        res[life] = (src[i]["no"], m, src[i].get("gnd_name", ""), src[i].get("ds_division_name", ""))
        used.add(i)

    with open(OUT, "w", newline="", encoding="utf-8") as f:
        w = csv.writer(f, lineterminator="\n")
        w.writerow(["life_code", "gn_no"])
        for life, *_ in ours:
            if life in res:
                w.writerow([life, res[life][0]])
    if len(sys.argv) > 2:
        with open(sys.argv[2], "w", newline="", encoding="utf-8") as f:
            w = csv.writer(f, lineterminator="\n")
            w.writerow(["life_code", "ds_id", "name_en", "gn_no", "match", "nsdi_name", "nsdi_ds"])
            for life, ds, _c, en, *_ in ours:
                r = res.get(life, ("", "unmatched", "", ""))
                w.writerow([life, ds, en, *r])
    meth = collections.Counter(v[1] for v in res.values())
    print(f"matched {len(res)}/{len(ours)} ({100*len(res)/len(ours):.1f}%)", dict(meth))


if __name__ == "__main__":
    main()
