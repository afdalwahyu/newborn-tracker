#!/usr/bin/env python3
"""Generate internal/growthdata/tables.json from the WHO Child Growth Standards
expanded LMS tables (xlsx).

The shipped artifact is internal/growthdata/tables.json (embedded at build time
by internal/growthdata/growthdata.go). It carries the 12 LMS tables plus their
provenance: the S_WHO_GROWTH source metadata and the 12 source workbook names,
row counts and sha256 hashes.

Usage:
  python3 scripts/gen_growthdata.py <dir-with-xlsx> > internal/growthdata/tables.json

Source files (WHO, 2006 weight/length/BMI, 2007 head circumference), expanded
tables for constructing national health cards:
  wfa-{girls,boys}.xlsx   weight-for-age,       day 0..1856
  lhfa-{girls,boys}.xlsx  length/height-for-age, day 0..1856
  bfa-{girls,boys}.xlsx   BMI-for-age,           day 0..1856
  hcfa-{girls,boys}.xlsx  head-circumference,    day 0..1856
  wfl-{girls,boys}.xlsx   weight-for-length,     45.0..110.0 cm, 0.1 cm steps
  wfh-{girls,boys}.xlsx   weight-for-height,     65.0..120.0 cm, 0.1 cm steps

Columns used: index, L, M, S (the SD columns are derived and not shipped).
The output shape matches the committed tables.json; formatting/ordering may
differ slightly, so prefer reviewing the regenerated file rather than diffing
byte-for-byte.
"""
import hashlib
import json
import os
import sys

import openpyxl

FILES = [
    ("weight_for_age", "girls", "female", "day", "wfa-girls.xlsx"),
    ("weight_for_age", "boys", "male", "day", "wfa-boys.xlsx"),
    ("length_for_age", "girls", "female", "day", "lhfa-girls.xlsx"),
    ("length_for_age", "boys", "male", "day", "lhfa-boys.xlsx"),
    ("bmi_for_age", "girls", "female", "day", "bfa-girls.xlsx"),
    ("bmi_for_age", "boys", "male", "day", "bfa-boys.xlsx"),
    ("head_for_age", "girls", "female", "day", "hcfa-girls.xlsx"),
    ("head_for_age", "boys", "male", "day", "hcfa-boys.xlsx"),
    ("weight_for_length", "girls", "female", "length_mm", "wfl-girls.xlsx"),
    ("weight_for_length", "boys", "male", "length_mm", "wfl-boys.xlsx"),
    ("weight_for_height", "girls", "female", "length_mm", "wfh-girls.xlsx"),
    ("weight_for_height", "boys", "male", "length_mm", "wfh-boys.xlsx"),
]

EXPECTED_ROWS = {"day": 1857, "length_mm": 651}  # wfh has 551; validated below

SOURCE = {
    "id": "S_WHO_GROWTH",
    "title": "WHO Child Growth Standards (2006, 2007) LMS tables (expanded, day 0-1856 / 0.1 cm)",
    "publisher": "World Health Organization",
    "issued": "2006 (weight, length, BMI, weight-for-length/height); 2007 (head circumference)",
    "url": "https://www.who.int/tools/child-growth-standards/standards",
    "licence": "WHO CC BY-NC-SA 3.0 IGO (adaptation, non-commercial; 2006/2007 reports print all rights reserved — see research/who-growth-and-feeding.md)",
    "retrieved_at": "2026-12-18",
}


def read_table(path):
    wb = openpyxl.load_workbook(path, read_only=True, data_only=True)
    ws = wb[wb.sheetnames[0]]
    rows = ws.iter_rows(values_only=True)
    header = [str(c).strip() if c is not None else "" for c in next(rows)]
    li, mi, si = header.index("L"), header.index("M"), header.index("S")
    out = []
    for r in rows:
        if r is None or r[0] is None:
            continue
        idx = r[0]
        out.append((idx, float(r[li]), float(r[mi]), float(r[si])))
    wb.close()
    return out


def main():
    if len(sys.argv) < 2:
        sys.exit("usage: gen_growthdata.py <dir-with-who-xlsx-workbooks>")
    src = sys.argv[1]
    tables = {}
    workbooks = []
    for indicator, _sexfile, sex, axis, fname in FILES:
        path = os.path.join(src, fname)
        rows = read_table(path)
        start = rows[0][0]
        step = rows[1][0] - rows[0][0]
        if axis == "day":
            assert rows[-1][0] == 1856 and step == 1, (fname, rows[-1][0], step)
        else:
            assert abs(step - 0.1) < 1e-6, (fname, step)
            start = int(round(start * 10))  # mm
            assert rows[-1][0] * 10 == int(rows[-1][0] * 10), fname
            rows = [(int(round(r[0] * 10)), r[1], r[2], r[3]) for r in rows]
            # every 0.1 cm step is one integer millimetre
            for i, r in enumerate(rows):
                assert r[0] == start + i, (fname, r[0], start + i)
        workbooks.append({
            "file": fname,
            "rows": len(rows),
            "sha256": hashlib.sha256(open(path, "rb").read()).hexdigest(),
        })
        tables[f"{indicator}/{sex}"] = {
            "indicator": indicator,
            "sex": sex,
            "index": axis,
            "start": start,
            "rows": [[float(fmt(L)), float(fmt(M)), float(fmt(S))] for _, L, M, S in rows],
        }

    data = {
        "source": SOURCE,
        "workbooks": workbooks,
        "tables": tables,
    }
    json.dump(data, sys.stdout, ensure_ascii=False, indent=2)
    sys.stdout.write("\n")


def fmt(v):
    s = "%.6g" % v
    if "e" in s:
        return s
    if "." not in s:
        s += ".0"
    return s


if __name__ == "__main__":
    main()
