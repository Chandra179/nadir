"""Current evaluation inputs and immutable collected sample validation."""

import hashlib
import json
from pathlib import Path, PurePosixPath
import re

GOLDEN = Path(__file__).with_name("golden") / "questions.json"
SAMPLES = Path(__file__).with_name("samples")

KINDS = ("fact", "multi_chunk_same_file", "distractor", "multi_file", "unanswerable")
ROW_FIELDS = {"id", "kind", "question", "relevant", "reviewed", "distractor_files", "reference"}


def normalize(text):
    # The indexer stores Markdown-stripped text, so inline code and emphasis
    # markers are dropped on both sides before comparing.
    return re.sub(r"\s+", " ", re.sub(r"[`*]", "", text)).strip()


def read_rows(path):
    path = Path(path).resolve()
    raw = path.read_bytes()
    rows = json.loads(raw.decode("utf-8"))
    if not isinstance(rows, list) or not rows:
        raise ValueError("golden set must be a nonempty JSON array")
    return rows, {"path": str(path), "sha256": hashlib.sha256(raw).hexdigest(),
                  "bytes": len(raw), "kind": "json"}


def load_golden(path):
    rows, snapshot = read_rows(path)
    return validate_golden(rows), snapshot


def validate_golden(rows):
    ids = set()
    normalized = []
    for index, row in enumerate(rows):
        label = f"golden item {index}"
        if not isinstance(row, dict) or set(row) - ROW_FIELDS:
            raise ValueError(f"{label}: expected only {sorted(ROW_FIELDS)}")
        identifier = row.get("id")
        if not isinstance(identifier, str) or not identifier.strip() or identifier in ids:
            raise ValueError(f"{label}: id must be a nonempty unique string")
        ids.add(identifier)
        label = f"golden item {identifier}"
        if row.get("kind") not in KINDS:
            raise ValueError(f"{label}: kind must be one of {KINDS}")
        if not isinstance(row.get("question"), str) or not row["question"].strip():
            raise ValueError(f"{label}: question must be a nonempty string")
        if not isinstance(row.get("reviewed"), bool):
            raise ValueError(f"{label}: reviewed must be true or false")
        if "reference" in row and (not isinstance(row["reference"], str) or not row["reference"].strip()):
            raise ValueError(f"{label}: reference must be a nonempty string")
        relevant = row.get("relevant")
        if not isinstance(relevant, list):
            raise ValueError(f"{label}: relevant must be an array")
        for rel in relevant:
            if (not isinstance(rel, dict) or set(rel) != {"file", "snippet"}
                    or not all(isinstance(rel[key], str) and rel[key].strip() for key in rel)):
                raise ValueError(f"{label}: each relevant entry needs a file and a snippet")
        if (row["kind"] == "unanswerable") != (not relevant):
            raise ValueError(f"{label}: only unanswerable items may have an empty relevant list")
        distractors = row.get("distractor_files", [])
        if not isinstance(distractors, list) or not all(isinstance(x, str) and x for x in distractors):
            raise ValueError(f"{label}: distractor_files must be an array of file names")
        if set(distractors) & {item["file"] for item in relevant}:
            raise ValueError(f"{label}: relevant file cannot also be a distractor")
        normalized.append({**row, "distractor_files": distractors})
    return normalized


def check_sources(rows, samples_dir):
    """Return label problems found by comparing the golden set with source files."""
    documents = {p.name: normalize(p.read_text(encoding="utf-8")) for p in Path(samples_dir).glob("*.md")}
    problems = []
    for row in rows:
        for rel in row["relevant"]:
            text = documents.get(rel["file"])
            if text is None:
                problems.append(f"{row['id']}: unknown file {rel['file']}")
                continue
            count = text.count(normalize(rel["snippet"]))
            if count != 1:
                problems.append(f"{row['id']}: snippet occurs {count} times in {rel['file']}: {rel['snippet'][:60]!r}")
        for name in row["distractor_files"]:
            if name not in documents:
                problems.append(f"{row['id']}: unknown distractor file {name}")
    return problems


def corpus_hashes(directory):
    files = {p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in Path(directory).glob("*.md")}
    if not files:
        raise ValueError(f"no Markdown fixtures in {directory}")
    return files


def verify_corpus(provenance, expected):
    documents = (provenance.get("corpus_inventory") or {}).get("documents")
    if not isinstance(documents, list) or not all(
            isinstance(d, dict) and isinstance(d.get("file_path"), str) for d in documents):
        raise ValueError("invalid document inventory")
    actual = {PurePosixPath(doc["file_path"]).name: doc.get("source_sha") for doc in documents}
    if len(actual) != len(documents) or actual != expected:
        raise ValueError("indexed corpus differs from fixtures (check names, duplicates and SHA-256)")


def load_dataset(path, samples_dir=SAMPLES):
    return dataset_snapshot(path, samples_dir)[0]


def dataset_snapshot(path, samples_dir=SAMPLES):
    rows, snapshot = read_rows(path)
    if isinstance(rows[0], dict) and "question" in rows[0]:
        golden = validate_golden(rows)
        problems = check_sources(golden, samples_dir)
        if problems:
            raise ValueError("; ".join(problems))
        snapshot["corpus"] = corpus_hashes(samples_dir)
        rows = [{"id": r["id"], "user_input": r["question"], "reference": r["reference"]}
                for r in golden if r["reviewed"] and "reference" in r]
        if not rows:
            raise ValueError("no reviewed reference answers")
        return rows, snapshot
    # Also accept standalone answer sets for user-supplied corpora.
    ids = set()
    normalized = []
    for index, row in enumerate(rows):
        if not isinstance(row, dict) or set(row) - {"id", "user_input", "reference"}:
            raise ValueError(f"sample {index}: expected user_input, reference and optional id")
        for field in ("user_input", "reference"):
            if not isinstance(row.get(field), str) or not row[field].strip():
                raise ValueError(f"sample {index}: {field} must be a nonempty string")
        identifier = row.get("id", f"sample-{index + 1}")
        if not isinstance(identifier, str) or not identifier.strip() or identifier in ids:
            raise ValueError(f"sample {index}: id must be nonempty and unique")
        ids.add(identifier)
        normalized.append({"id": identifier, "user_input": row["user_input"], "reference": row["reference"]})
    return normalized, snapshot


def load_capture(path):
    capture = json.loads(Path(path).read_text(encoding="utf-8"))
    if not isinstance(capture, dict) or capture.get("schema_version") != 1 or capture.get("producer") != "nadir-eval":
        raise ValueError("unsupported capture")
    if not isinstance(capture.get("samples"), list) or not isinstance(capture.get("provenance"), dict):
        raise ValueError("invalid capture")
    planned = capture["provenance"].get("planned", len(capture["samples"]))
    if type(planned) is not int or planned < len(capture["samples"]):
        raise ValueError("invalid planned sample count")
    identifiers = set()
    for row in capture["samples"]:
        if not isinstance(row, dict) or not isinstance(row.get("sample_id"), str) or row["sample_id"] in identifiers:
            raise ValueError("invalid or duplicate captured sample")
        identifiers.add(row["sample_id"])
        for key in ("user_input", "reference"):
            if not isinstance(row.get(key), str) or not row[key].strip():
                raise ValueError(f"capture requires {key}")
        if row.get("status") not in {"completed", "failed"} or not isinstance(row.get("errors"), list):
            raise ValueError("invalid captured status")
        if row["status"] == "completed":
            if not isinstance(row.get("response"), str) or not row["response"].strip():
                raise ValueError("completed capture requires response")
            for key in ("retrieved_contexts", "admitted_contexts"):
                if not isinstance(row.get(key), list) or not all(isinstance(x, str) for x in row[key]):
                    raise ValueError(f"capture requires string array {key}")
    return capture
