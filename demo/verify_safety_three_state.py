#!/usr/bin/env python3
"""Verify the three-state examples of the configured checks (demo/safety_three_state).

Each entry of manifest.json is one finding code of `koichiro --safety`, shown as three small
projects:

    A  what triggers it                 -> not accepted, with that finding
    B  a half-fix                       -> not accepted, still with that finding
    C  the fix                          -> accepted, no findings

Every state is run through ./koichiro and must give exactly that, and the verdict the manifest records.
The MCP server's `explain_finding` answers for these codes from the same files, which are a part of
the program.

Usage, from the repository root with ./koichiro built:
    python3 demo/verify_safety_three_state.py
"""
import json, os, subprocess, sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
CORPUS = os.path.join(HERE, "safety_three_state")
STATES = ("A", "B", "C")


def run(project):
    out = subprocess.run([os.path.join(ROOT, "koichiro"), "--format=json", "--safety=" + project],
                         capture_output=True, text=True, cwd=ROOT).stdout
    try:
        d = json.loads(out)
    except json.JSONDecodeError:
        return None
    codes = {f["code"] for f in d.get("findings", [])}
    for o in d.get("obligations") or []:
        codes |= {f["code"] for f in o.get("findings", [])}
    return {"status": d.get("status", ""), "accepted": bool(d.get("accepted")),
            "codes": sorted(codes)}


def main():
    entries = json.load(open(os.path.join(CORPUS, "manifest.json")))["entries"]
    ok = True
    on_disk = {d for d in os.listdir(CORPUS) if os.path.isdir(os.path.join(CORPUS, d))}
    listed = {e["dir"] for e in entries}
    for d in sorted(on_disk - listed):
        print("DRIFT: %s is on disk but missing from manifest.json" % d); ok = False
    for d in sorted(listed - on_disk):
        print("DRIFT: manifest.json lists %s but it is not on disk" % d); ok = False
    for e in entries:
        print("\n=== %s   (%s) ===" % (e["code"], e["dir"]))
        for st in STATES:
            directory = os.path.join(CORPUS, e["dir"], st)
            project = os.path.join(directory, "project.json")
            if not os.path.exists(project):
                print("  %s : (missing)" % st); ok = False
                continue
            r = run(project)
            if r is None:
                print("  %s : no result" % st); ok = False
                continue
            if st == "C":
                good = r["accepted"] and not r["codes"]
                want = "accepted, no findings"
            else:
                good = (not r["accepted"]) and r["codes"] == [e["code"]]
                want = "not accepted, with %s only" % e["code"]
            print("  %s : %-11s accepted=%-5s %s  %s" % (
                st, r["status"], r["accepted"], r["codes"],
                "✓" if good else "✗ expected: " + want))
            ok = ok and good
            verdict = ("accepted (%s)" % r["status"] if r["accepted"]
                       else "not accepted (%s): %s" % (r["status"], ", ".join(r["codes"])))
            if verdict != e["verdict"][st]:
                print("  ✗ manifest.json records: " + e["verdict"][st]); ok = False
    print("\n" + ("ALL CONFIGURED-CHECK EXAMPLES PASS" if ok else "FAILED"))
    sys.exit(0 if ok else 1)


if __name__ == "__main__":
    main()
