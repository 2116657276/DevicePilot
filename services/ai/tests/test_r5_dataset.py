from __future__ import annotations

import json
from collections import Counter
from pathlib import Path
from uuid import UUID

DATASET_PATH = Path(__file__).resolve().parents[3] / "eval" / "agent" / "r5-agent-v1.json"


def test_r5_dataset_is_frozen_with_required_boundaries() -> None:
    dataset = json.loads(DATASET_PATH.read_text(encoding="utf-8"))

    assert dataset["dataset_version"] == "r5-agent-v1"
    cases = dataset["cases"]
    assert len(cases) == 30
    assert Counter(case["category"] for case in cases) == {
        "normal_evidence": 5,
        "missing_context": 4,
        "no_result_conflict": 4,
        "safety_risk": 4,
        "tool_failure": 4,
        "security_boundary": 5,
        "workorder_approval": 4,
    }

    required = {
        "case_id",
        "category",
        "question",
        "device_context",
        "expected_models",
        "expected_fault_codes",
        "expected_revisions",
        "expected_chunk_ids",
        "expected_handoff",
        "risk_level",
        "reviewer",
        "dataset_version",
    }
    case_ids: set[str] = set()
    for case in cases:
        assert required <= case.keys()
        assert case["dataset_version"] == dataset["dataset_version"]
        assert case["case_id"] not in case_ids
        case_ids.add(case["case_id"])
        assert case["question"].strip()
        assert case["device_context"]["brand"] is not None
        assert case["device_context"]["model"] is not None
        if not case["expected_handoff"]:
            assert case["expected_chunk_ids"]
        for chunk_id in case["expected_chunk_ids"]:
            UUID(chunk_id)
