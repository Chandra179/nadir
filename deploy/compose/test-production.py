#!/usr/bin/python3
"""Render the real production files with synthetic settings, without Podman."""
import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

import yaml


class ProductionCompose(unittest.TestCase):
    def setUp(self):
        self.scratch = tempfile.TemporaryDirectory()
        self.addCleanup(self.scratch.cleanup)
        self.root = Path(self.scratch.name)
        dest = self.root / "deploy/compose"
        dest.mkdir(parents=True)
        for name in ("production", "compose.yaml", "compose.production.yaml"):
            shutil.copy(Path(__file__).parent / name, dest)
        # podman-compose checks the CLI version even for a local config render.
        podman = self.root / "podman"
        podman.write_text('#!/bin/sh\necho "podman version 5.0.0"\n')
        podman.chmod(0o700)
        self.required = {
            "GOOGLE_CLIENT_ID": "test-id",
            "GOOGLE_CLIENT_SECRET": "test-secret",
            "GOOGLE_REDIRECT_URI": "https://nadir.chan179.com/api/v1/auth/google/callback",
            "SESSION_SECRET": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
            "AI_DAILY_BUDGET_MICRO_USD": "1000000",
            "AI_MAX_REQUEST_MICRO_USD": "20000",
        }

    def render(self, values):
        secret = self.root / ".config/secrets/nadir.env"
        secret.parent.mkdir(parents=True, exist_ok=True)
        (self.root / ".env").write_text("GOOGLE_CLIENT_ID=wrong-source\n")
        secret.write_text("".join(f"{k}={v}\n" for k, v in values.items()))
        return subprocess.run(
            ["deploy/compose/production", "config"],
            cwd=self.root,
            env={"PATH": f"{self.root}:/usr/bin:/bin", "HOME": str(self.root)},
            capture_output=True,
            text=True,
        )

    def test_defaults_and_overrides(self):
        for overrides in ({}, {"AI_DAILY_CALLS_PER_USER": "20", "GATES_GENERATION_MAX_CONCURRENT": "3"}):
            values = self.required | overrides
            result = self.render(values)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertNotIn("${", result.stdout)
            services = yaml.safe_load(result.stdout)["services"]
            app = services["app"]
            self.assertEqual(app["environment"]["GOMEMLIMIT"], "576MiB")
            for name, cpu, memory in (("app", 1, "768m"), ("dashboard", 0.25, "128m")):
                service = services[name]
                self.assertEqual(service["image"], f"localhost/nadir_{name}:latest")
                self.assertEqual(float(service["cpus"]), cpu)
                self.assertEqual(service["mem_limit"], memory)
                self.assertEqual(service["environment"]["GOMAXPROCS"], "1")
                self.assertEqual(service["restart"], "on-failure:5")
            expected = {"NADIR_PRODUCTION": "true", "AI_DAILY_CALLS_PER_USER": "100",
                        "GATES_GENERATION_MAX_CONCURRENT": "2"} | values
            for key, value in expected.items():
                self.assertEqual(app["environment"][key], value)
            self.assertIn("usage:/var/lib/nadir/usage", app["volumes"])

    def test_pdf_with_credentials(self):
        for override, expected in (({}, "true"), ({"PDF_ENABLED": "false"}, "false")):
            result = self.render(self.required | {"LLAMA_CLOUD_API_KEY": "test-key"} | override)
            self.assertEqual(result.returncode, 0, result.stderr)
            app = yaml.safe_load(result.stdout)["services"]["app"]
            self.assertEqual(app["environment"]["PDF_ENABLED"], expected)

    def test_missing_production_setting(self):
        for key in self.required:
            with self.subTest(key=key):
                values = self.required.copy()
                del values[key]
                self.assertNotEqual(self.render(values).returncode, 0)


if __name__ == "__main__":
    unittest.main()
