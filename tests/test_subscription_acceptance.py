import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path


SCRIPT = Path(__file__).resolve().parents[1] / "scripts" / "subscription_acceptance.py"


def diagnosis(**changes):
    data = {
        "subId": "private-fixture-id",
        "target": "mihomo",
        "format": "clash",
        "nodeCountBasis": "generated",
        "totalInbounds": 1,
        "outputNodes": 1,
        "skippedNodes": 0,
        "udpCapableNodes": 1,
        "udpUnsupportedNodes": 0,
        "skipReasons": None,
        "warnings": ["private-fixture-warning"],
        "aiPolicy": {"groups": ["private-fixture-group"]},
    }
    data.update(changes)
    return data


class SubscriptionAcceptanceTests(unittest.TestCase):
    def run_cli(self, after, before=..., **overrides):
        with tempfile.TemporaryDirectory() as directory:
            args = []
            for phase, date, sample in (("before", "2026-12-09", before), ("after", "2026-12-10", after)):
                if sample is ...:
                    continue
                filename = "not-collected"
                if sample is not None:
                    path = Path(directory) / (phase + "-private-fixture-path.json")
                    path.write_text(json.dumps(sample), encoding="utf-8-sig")
                    filename = str(path)
                args.extend([
                    "--" + phase, overrides.get(phase + "_node", "node-01"), "3.7.8",
                    overrides.get(phase + "_at", date + "T01:00:00Z"), filename,
                ])
            output = subprocess.run([sys.executable, str(SCRIPT), *args], text=True, capture_output=True)
        self.assertNotIn("private-fixture", output.stdout + output.stderr)
        return output

    def test_reports_regression_and_redacts_reasons(self):
        result = self.run_cli(diagnosis(
            totalInbounds=3, skippedNodes=2, skipReasons=[
                {"inboundId": 871, "protocol": "private-fixture-protocol",
                 "reason": "protocol is not supported by subscription output"},
                {"reason": "private-fixture-unknown-reason"},
            ],
        ), before=diagnosis())
        self.assertEqual(result.returncode, 0, result.stderr)
        report = json.loads(result.stdout)
        self.assertEqual(report["after"]["status"], "partial")
        self.assertEqual(report["before"]["observedAt"], "2026-12-09T01:00:00Z")
        self.assertEqual(report["after"]["panelVersion"], "3.7.8")
        self.assertEqual(report["after"]["node"], "node-01")
        self.assertEqual(report["comparison"]["outcome"], "regression")
        self.assertEqual(report["comparison"]["delta"]["skippedNodes"], 2)
        self.assertEqual(report["comparison"]["reasonDelta"], {"unsupported_protocol": 1, "other": 1})
        self.assertNotIn("inboundId", result.stdout)

    def test_rejects_different_subscription_without_exposing_it(self):
        result = self.run_cli(diagnosis(subId="private-fixture-other"), before=diagnosis())
        self.assertEqual(result.returncode, 2)
        self.assertEqual(result.stdout, "")
        self.assertIn("same subscription", result.stderr)

    def test_cannot_mix_node_target_format_or_reversed_time(self):
        for sample, overrides in (
            (diagnosis(target="stash"), {}),
            (diagnosis(format="uri"), {}),
            (diagnosis(), {"before_node": "node-02"}),
            (diagnosis(), {"after_at": "2026-12-09T02:00:00+02:00"}),
        ):
            with self.subTest(overrides=overrides):
                result = self.run_cli(sample, before=diagnosis(), **overrides)
                self.assertEqual(result.returncode, 2)
                self.assertEqual(result.stdout, "")

    def test_missing_sample_differs_from_empty_and_unsupported(self):
        empty = diagnosis(totalInbounds=0, outputNodes=0, udpCapableNodes=0)
        result = json.loads(self.run_cli(empty, before=None).stdout)
        self.assertEqual(result["after"]["status"], "empty")
        self.assertEqual(result["before"]["status"], "not_collected")
        self.assertNotIn("outputNodes", result["before"])
        self.assertEqual(result["comparison"], {"outcome": "not_comparable"})
        skipped = diagnosis(outputNodes=0, udpCapableNodes=0, skippedNodes=1, skipReasons=[
            {"reason": "protocol is not supported by subscription output"},
        ])
        result = json.loads(self.run_cli(diagnosis(), before=skipped).stdout)
        self.assertEqual(result["before"]["status"], "no_output")
        self.assertEqual(result["after"]["status"], "ok")
        self.assertEqual(result["comparison"]["outcome"], "improvement")
        self.assertEqual(result["comparison"]["reasonDelta"], {"unsupported_protocol": -1})

    def test_accepts_multiple_nodes_per_inbound_and_missing_udp_counts(self):
        sample = diagnosis(outputNodes=3, udpCapableNodes=3)
        older = sample.copy()
        del older["udpCapableNodes"], older["udpUnsupportedNodes"]
        result = json.loads(self.run_cli(sample, before=older).stdout)
        self.assertIsNone(result["comparison"]["delta"]["udpCapableNodes"])
        self.assertIsNone(result["before"]["udpUnsupportedNodes"])
        self.assertEqual(result["comparison"]["outcome"], "changed")
        result = json.loads(self.run_cli(sample).stdout)
        self.assertNotIn("comparison", result)
        self.assertEqual(result["after"]["status"], "ok")

    def test_estimated_diagnostic_cannot_claim_success_or_compare_with_generated(self):
        historical = diagnosis()
        del historical["nodeCountBasis"]
        for after, reason in ((diagnosis(outputNodes=2, udpCapableNodes=2), "different_count_basis"),
                              (historical, "estimated_counts")):
            with self.subTest(reason=reason):
                result = self.run_cli(after, before=historical)
                self.assertEqual(result.returncode, 0, result.stderr)
                report = json.loads(result.stdout)
                self.assertEqual(report["before"]["status"], "estimated")
                self.assertEqual(report["before"]["nodeCountBasis"], "estimated")
                self.assertEqual(report["comparison"], {"outcome": "not_comparable", "reason": reason})

    def test_argument_error_redacts_extra_private_path_segment(self):
        result = subprocess.run(
            [sys.executable, str(SCRIPT), "--after", "node-01", "unknown", "2026-12-10T01:00:00Z",
             "unquoted", "private-fixture path.json"], text=True, capture_output=True,
        )
        self.assertEqual(result.returncode, 2)
        self.assertEqual(result.stdout, "")
        self.assertIn("usage:", result.stderr)
        self.assertNotIn("private-fixture", result.stderr)

    def test_rejects_http_errors_malformed_counts_and_private_target(self):
        for sample in (
            {"error": "private-fixture-backend-error"}, [], diagnosis(target="private-fixture-name"),
            diagnosis(outputNodes=True), diagnosis(outputNodes=-1), diagnosis(totalInbounds=0),
            diagnosis(udpCapableNodes=0), diagnosis(skipReasons=[{"reason": "private-fixture-invalid"}]),
            diagnosis(nodeCountBasis="private-fixture-unknown-basis"),
        ):
            with self.subTest(sample_type=type(sample).__name__):
                result = self.run_cli(sample)
                self.assertEqual(result.returncode, 2)
                self.assertEqual(result.stdout, "")


if __name__ == "__main__":
    unittest.main()
