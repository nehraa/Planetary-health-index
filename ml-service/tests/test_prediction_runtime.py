import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

import config  # noqa: E402
from models.prediction import Predictor  # noqa: E402


class PredictionRuntimeStatusTest(unittest.TestCase):
    def test_runtime_status_reports_missing_manifest(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            output_dir = Path(tmpdir) / "kaggle" / "outputs" / "run-1"
            output_dir.mkdir(parents=True, exist_ok=True)
            artifact = output_dir / "planetary_health_long_run_best.keras"
            artifact.write_bytes(b"artifact")

            with mock.patch.object(config, "REPO_ROOT", Path(tmpdir)), \
                 mock.patch.object(config, "NEURAL_MODEL_PATH", ""), \
                 mock.patch.object(config, "NEURAL_MODEL_ENABLED", True), \
                 mock.patch.object(config, "NEURAL_MODEL_PREFERENCE", "best"), \
                 mock.patch.object(config, "NEURAL_REQUIRE_MANIFEST", True):
                predictor = Predictor()
                status = predictor.runtime_status()

        self.assertTrue(status["artifact_present"])
        self.assertFalse(status["manifest_present"])

    def test_runtime_status_reports_manifest_presence(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            output_dir = Path(tmpdir) / "kaggle" / "outputs" / "run-2"
            output_dir.mkdir(parents=True, exist_ok=True)
            artifact = output_dir / "planetary_health_long_run_best.keras"
            artifact.write_bytes(b"artifact")
            (output_dir / "planetary_health_long_run_summary.json").write_text("{}", encoding="utf-8")
            (output_dir / "source_inventory.json").write_text("[]", encoding="utf-8")

            with mock.patch.object(config, "REPO_ROOT", Path(tmpdir)), \
                 mock.patch.object(config, "NEURAL_MODEL_PATH", ""), \
                 mock.patch.object(config, "NEURAL_MODEL_ENABLED", True), \
                 mock.patch.object(config, "NEURAL_MODEL_PREFERENCE", "best"), \
                 mock.patch.object(config, "NEURAL_REQUIRE_MANIFEST", True):
                predictor = Predictor()
                status = predictor.runtime_status()

        self.assertTrue(status["artifact_present"])
        self.assertTrue(status["manifest_present"])


if __name__ == "__main__":
    unittest.main()
