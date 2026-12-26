"""Independent mutation tests for the retained positive evidence."""
import copy
import json
from pathlib import Path
import subprocess
import sys
import unittest

HERE = Path(__file__).resolve().parent
SAMPLE = HERE.parent / "docs/results/g16/pg-smoke.json"


def check(data):
    return subprocess.run(
        [sys.executable, str(HERE / "check.py"), "-"],
        input=json.dumps(data), capture_output=True, text=True, timeout=10,
    )


class Recount(unittest.TestCase):
    def test_recount(self):
        source = json.loads(SAMPLE.read_text())
        self.assertEqual(check(source).returncode, 0)
        for section, field in (("Steady", "Accepted"), ("Steady", "NoContent"),
                               ("LedgerCumulative", "Reserved")):
            with self.subTest(field=field):
                altered = copy.deepcopy(source)
                altered["Stages"][1][section][field] += 1
                result = check(altered)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(field, result.stderr)

    def test_coverage(self):
        source = json.loads(SAMPLE.read_text())
        for name in ("P99", "Waits", "missing contrast"):
            with self.subTest(name=name):
                altered = copy.deepcopy(source)
                stages = altered["Stages"]
                if name == "P99":
                    stages[0]["Steady"]["TTFT"]["P99"] = 1
                elif name == "Waits":
                    del next(s for s in stages if s["Tenants"] == 4)["Waits"]
                else:
                    altered["Stages"] = [s for s in stages if s["Tenants"] == 1]
                self.assertEqual(check(altered).returncode, 1)


if __name__ == "__main__":
    unittest.main()
