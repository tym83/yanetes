#!/usr/bin/env python3
"""Verify both conformance suites and export results without test log streams."""
import argparse
import datetime
import json
from pathlib import Path
import re
import shlex
import sys
import xml.etree.ElementTree as ET

p = argparse.ArgumentParser()
p.add_argument("--root", type=Path, default=Path("/work/e2e"))
p.add_argument("--parallel", required=True)
p.add_argument("--serial", required=True)
p.add_argument("--commit", required=True)
p.add_argument("--output", type=Path, required=True)
a = p.parse_args()
a.output.mkdir(parents=True, exist_ok=False)
result = {"commit": a.commit, "suites": [], "uniqueTests": 0,
          "export": "Executed conformance test metadata; system-out and system-err omitted because tests may log temporary credentials."}
names = set()
transcript = ["# Kubernetes v1.37.1 · verified conformance results",
              "# " + datetime.datetime.now(datetime.timezone.utc).isoformat(),
              "$ " + shlex.join(["python3"] + sys.argv), ""]
hashes = []
for tag, expected in ((a.parallel, 433), (a.serial, 29)):
    path = a.root / tag
    assert (path / "exit-code").read_text().strip() == "0", tag
    source = ET.parse(path / "junit.xml")
    assert not list(source.iter("failure")) and not list(source.iter("error")), tag
    cases = [case for case in source.iter("testcase") if "[It]" in case.get("name", "")
             and "[Conformance]" in case.get("name", "") and case.find("skipped") is None]
    assert len(cases) == expected, (tag, len(cases))
    assert all(case.get("status") == "passed" for case in cases)
    for case in cases:
        assert case.get("name") not in names, "duplicate executed test"
        names.add(case.get("name"))
    build = (path / "build.txt").read_text()
    assert build.splitlines()[0] == "commit: " + a.commit, tag
    hashes.append(build.splitlines()[2:])
    log = (path / "run.log").read_text()
    lines = [line for line in log.splitlines() if re.match(r"^(Ran \d+ of|SUCCESS!|Ginkgo ran|Test Suite Passed)", line)]
    assert len(lines) == 4, (tag, lines)
    transcript.extend([tag + ":"] + lines + [""])
    result["suites"].append({"tag": tag, "passed": len(cases), "exitCode": 0, "build": build,
                             "summary": lines, "tests": [case.attrib for case in cases]})
    exported = ET.Element("testsuites")
    suite = ET.SubElement(exported, "testsuite", name=tag, tests=str(len(cases)), failures="0", errors="0", skipped="0")
    for case in cases:
        ET.SubElement(suite, "testcase", **case.attrib)
    ET.indent(exported)
    ET.ElementTree(exported).write(a.output / (tag + "-results.xml"), encoding="utf-8", xml_declaration=True)
assert hashes[0] == hashes[1], "binary hashes differ between suites"
assert len(names) == 462
result["uniqueTests"] = len(names)
transcript += ["462 distinct conformance tests passed; both exit codes are 0.",
               "Binary hashes match between the two suites."]
(a.output / "yanetes-conformance.json").write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n")
(a.output / "yanetes-conformance.txt").write_text("\n".join(transcript) + "\n")
print("\n".join(transcript))
