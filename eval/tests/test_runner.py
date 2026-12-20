import asyncio
import contextlib
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import io
import tempfile
import unittest
from unittest.mock import AsyncMock, patch

from eval.__main__ import main
from eval.dataset import load_capture, load_dataset
from eval.judge import JudgeConfig, METRICS
from eval.report import validate_report
from eval.runner import Run, collect, score


class FakeApi:
    instances = []
    def __init__(self, host, timeout):
        self.cleaned = False
        self.instances.append(self)
    async def provenance(self):
        return {"corpus_inventory": {"documents": ["source"]}}
    async def turn(self, query, top_k):
        if query == "fail":
            raise RuntimeError("generation failure")
        if query == "interrupt":
            raise asyncio.CancelledError()
        return {"results": [{"text": "full", "retrieval_rank": 1}],
                "citations": [{"text": "truncated", "truncated": True}]}, "answer"
    async def cleanup(self):
        self.cleaned = True
        return []
    async def close(self):
        pass


class FakeJudge:
    value = .2
    async def score(self, name, sample):
        if sample["user_input"] == "judge-failure":
            raise RuntimeError("bad judge JSON")
        if sample["user_input"] == "judge-timeout":
            await asyncio.sleep(1)
        if sample["user_input"] == "judge-interrupt":
            raise asyncio.CancelledError()
        return self.value
    def __init__(self, config):
        pass
    async def close(self):
        pass


class RunnerTests(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.dataset = self.root / "dataset.json"
        self.addCleanup(patch.stopall)
        patch.dict(os.environ, {"GROQ_API_KEY": "fake-groq-key"}).start()
        self.config = JudgeConfig("https://judge/v1", "test-model", "GROQ_API_KEY", timeout=.02)

    def inputs(self, *queries):
        self.dataset.write_text(json.dumps([{"user_input": query, "reference": "reference"} for query in queries]))

    async def capture(self, *queries):
        self.inputs(*queries)
        run = Run("collect", {}, self.root / "collect")
        capture = await collect(run, self.dataset, "http://unused", api_factory=FakeApi)
        run.finish()
        return run, capture

    async def test_rescore_without_api_and_immutable_capture(self):
        collected, capture = await self.capture("question")
        before = capture.read_bytes()
        for index in (1, 2):
            run = Run("score", {}, self.root / f"score{index}")
            with patch("eval.runner.ApiClient", side_effect=AssertionError("no API during scoring")):
                await score(run, capture, self.config, judge_factory=FakeJudge)
            run.finish()
            self.assertEqual(run.record["status"], "completed")
            self.assertEqual(run.record["summary"]["scored_samples"], 1)
            self.assertEqual(run.record["provenance"]["capture"]["sha256"], hashlib.sha256(before).hexdigest())
            for metric in METRICS:
                self.assertEqual(run.record["summary"]["metrics"][metric]["mean"], .2)
            validate_report(json.loads((run.path / "report.json").read_text()))
            for a in run.record["artifacts"]:
                self.assertEqual(hashlib.sha256((run.path / a["path"]).read_bytes()).hexdigest(), a["sha256"])
        self.assertEqual(capture.read_bytes(), before)
        with self.assertRaises(FileExistsError):
            Run("score", {}, self.root / "score1")

    async def test_corpus_mismatch_stops_answer_collection(self):
        from eval.dataset import GOLDEN
        run = Run("collect", {}, self.root / "collect")
        with self.assertRaisesRegex(ValueError, "inventory"):
            await collect(run, GOLDEN, "http://unused", api_factory=FakeApi)
        self.assertEqual(run.record["summary"]["completion_rate"], 0)
        self.assertEqual(run.record["summary"]["collected"], 0)

    async def test_partial_collect_and_repetitions(self):
        self.inputs("good", "fail")
        run = Run("run", {}, self.root / "run")
        capture = await collect(run, self.dataset, "http://unused", repetitions=2, api_factory=FakeApi)
        self.assertEqual(len(load_capture(capture)["samples"]), 4)
        await score(run, capture, self.config, judge_factory=FakeJudge)
        run.finish()
        self.assertEqual(run.record["status"], "failed")
        self.assertEqual(run.record["summary"]["scored_samples"], 2)
        summary = run.record["summary"]
        self.assertEqual(summary["completion_rate"], .5)
        self.assertEqual(summary["fully_scored"], 2)
        self.assertEqual(summary["metrics"]["faithfulness"]["coverage"], .5)
        self.assertTrue(FakeApi.instances[-1].cleaned)

    async def test_judge_that_is_the_answer_model_is_flagged_not_failed(self):
        def readiness(model):
            return {"api": {"readiness": {"checks": {"generator": {"model": model}}}}} if model else {}
        for answerer, judge, expected in [("test-model", "test-model", True), ("test-model:latest", "test-model", False),
                                          ("other-model", "test-model", False), (None, "test-model", None)]:
            with self.subTest(answerer=answerer), tempfile.TemporaryDirectory() as folder:
                capture = Path(folder) / "capture.json"
                capture.write_text(json.dumps({"schema_version": 1, "producer": "nadir-eval", "provenance": readiness(answerer), "samples": [{
                    "sample_id": "s", "user_input": "question", "reference": "ref", "response": "answer",
                    "retrieved_contexts": ["full"], "admitted_contexts": ["short"], "status": "completed", "errors": []}]}))
                run = Run("score", {}, Path(folder) / "output")
                warning = io.StringIO()
                with contextlib.redirect_stderr(warning):
                    await score(run, capture, JudgeConfig("https://judge/v1", judge, "GROQ_API_KEY", timeout=.5), judge_factory=FakeJudge)
                run.finish()
                self.assertEqual(run.record["status"], "completed")
                self.assertIs(run.record["provenance"]["judge"]["is_generator_model"], expected)
                self.assertEqual("answer model" in warning.getvalue(), expected is True)
                validate_report(json.loads((run.path / "report.json").read_text()))

    async def test_judge_failures_deadlines_and_nan(self):
        for query in ("judge-failure", "judge-timeout", "question"):
            with self.subTest(query=query), tempfile.TemporaryDirectory() as folder:
                capture = Path(folder) / "capture.json"
                capture.write_text(json.dumps({"schema_version": 1, "producer": "nadir-eval", "provenance": {}, "samples": [{
                    "sample_id": "s", "user_input": query, "reference": "ref", "response": "answer",
                    "retrieved_contexts": ["full"], "admitted_contexts": ["short"], "status": "completed", "errors": []}]}))
                run = Run("score", {}, Path(folder) / "output")
                with patch.object(FakeJudge, "value", float("nan")):
                    await score(run, capture, self.config, judge_factory=FakeJudge)
                run.finish()
                self.assertEqual(run.record["status"], "failed")
                self.assertIn("no samples produced a finite score", run.record["errors"])
                expected = "undefined" if query == "question" else "failed"
                for metric in METRICS:
                    self.assertEqual(run.record["results"]["samples"][0]["metrics"][metric]["status"], expected)

    async def test_context_metrics_are_opt_in(self):
        _, capture = await self.capture("question")
        for enabled in [False, True]:
            run = Run("score", {}, self.root / str(enabled))
            await score(run, capture, self.config, judge_factory=FakeJudge, context_metrics=enabled)
            self.assertEqual("context_recall" in run.record["summary"]["metrics"], enabled)

    async def test_empty_contexts_do_not_invent_scores(self):
        _, capture = await self.capture("question")
        data = json.loads(capture.read_text())
        data["samples"][0].update(retrieved_contexts=[], admitted_contexts=[])
        capture.write_text(json.dumps(data))
        run = Run("score", {}, self.root / "score")
        await score(run, capture, self.config, judge_factory=FakeJudge)
        run.finish()
        self.assertEqual(run.record["status"], "completed")
        self.assertEqual(run.record["summary"]["metrics"]["faithfulness"]["undefined"], 1)
        self.assertEqual(run.record["summary"]["metrics"]["factual_correctness"]["scored"], 1)

    async def test_interruption_saves_capture_and_scores(self):
        self.inputs("good", "interrupt")
        run = Run("collect", {}, self.root / "collect")
        with self.assertRaises(asyncio.CancelledError):
            await collect(run, self.dataset, "http://unused", api_factory=FakeApi)
        run.finish(True)
        self.assertTrue((run.path / "capture.json").exists())
        self.assertTrue(FakeApi.instances[-1].cleaned)
        data = load_capture(run.path / "capture.json")
        data["samples"][0]["user_input"] = "judge-interrupt"
        capture = self.root / "interrupted-capture.json"
        capture.write_text(json.dumps(data))
        scored = Run("score", {}, self.root / "score")
        with self.assertRaises(asyncio.CancelledError):
            await score(scored, capture, self.config, judge_factory=FakeJudge)
        scored.finish(True)
        self.assertTrue((scored.path / "scores.csv").exists())
        self.assertEqual(scored.record["status"], "interrupted")


class InputTests(unittest.TestCase):
    def test_dataset_rejects_legacy_empty_invalid_and_duplicate(self):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "data.json"
            good = {"user_input": "question", "reference": "reference"}
            for value in ({"schema_version": 3, "queries": []}, [], [good, {**good, "id": "sample-1"}],
                          [{**good, "reference": " "}], [{**good, "unknown": True}], [{**good, "id": 2}]):
                path.write_text(json.dumps(value))
                with self.assertRaises(ValueError):
                    load_dataset(path)
            path.write_text(json.dumps([good]))
            self.assertEqual(load_dataset(path)[0]["id"], "sample-1")

    def test_missing_optional_dependency_stops_before_collection(self):
        with patch("eval.judge.find_spec", return_value=None), contextlib.redirect_stderr(io.StringIO()) as errors:
            with self.assertRaises(SystemExit):
                main(["run", "--host", "http://unused"])
            self.assertIn("requirements-ragas.lock", errors.getvalue())

    def test_judge_credentials_and_endpoint(self):
        with patch.dict(os.environ, {"JUDGE_TEST_KEY": "private"}):
            config = JudgeConfig("https://host/v1", "explicit", "JUDGE_TEST_KEY")
            config.validate()
            self.assertNotIn("private", json.dumps(config.provenance()))
        with self.assertRaises(ValueError):
            JudgeConfig("http://local/v1", "model", "NONEXISTENT_NADIR_JUDGE_KEY").validate()
        with self.assertRaises(ValueError):
            JudgeConfig("http://local/v1", " ").validate()
        with self.assertRaises(ValueError):
            JudgeConfig("http://local/v1", "model", reasoning_effort=" ").validate()
        config = JudgeConfig("https://judge.example/v1", "openai/gpt-oss-120b", "JUDGE_TEST_KEY", reasoning_effort="low")
        with patch.dict(os.environ, {"JUDGE_TEST_KEY": "private"}):
            config.validate()
        self.assertEqual(config.provenance()["reasoning_effort"], "low")

    @patch("eval.__main__.require_ragas", lambda: None)
    def test_cli_judge_failure_and_interruption_exit_codes(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            capture = root / "capture.json"
            capture.write_text(json.dumps({"schema_version": 1, "producer": "nadir-eval", "provenance": {}, "samples": []}))
            for name, error, code, status in (("failure", RuntimeError("judge failed"), 1, "failed"),
                                               ("interrupted", asyncio.CancelledError(), 130, "interrupted")):
                with self.subTest(name=name), patch.dict(os.environ, {"GROQ_API_KEY": "fake"}), patch("eval.__main__.score", new=AsyncMock(side_effect=error)):
                    result = main(["score", "--capture", str(capture), "--judge-base-url", "https://judge/v1",
                                   "--judge-model", "explicit", "--output-dir", str(root / name)])
                self.assertEqual(result, code)
                report = json.loads((root / name / "report.json").read_text())
                self.assertEqual(report["runs"][0]["status"], status)
                self.assertTrue(report["runs"][0]["errors"])

    def test_cli_failure_nonzero_with_report(self):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder)
            (path / "data.json").write_text('[{"user_input":"question","reference":"reference"}]')
            result = subprocess.run([sys.executable, "-m", "eval", "collect", "--dataset", str(path / "data.json"),
                                     "--host", "http://127.0.0.1:1", "--timeout", ".05", "--output-dir", str(path / "output")],
                                    capture_output=True, text=True)
            self.assertEqual(result.returncode, 1, result.stderr)
            report = json.loads((path / "output/report.json").read_text())
            self.assertEqual(report["runs"][0]["status"], "failed")
