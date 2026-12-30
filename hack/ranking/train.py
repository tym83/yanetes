#!/usr/bin/env python3
"""Train the distribution's small ranking model on explicit synthetic policy data.

The 1,922 inputs are 8 operational signals and 1,914 hashed identity/label bins.
This is our reproducible policy model, not Yandex's search model or leaked code.
Run with catboost==1.2.10 and numpy==2.5.4 in the workshop builder.
"""
import json
import pathlib

import catboost
import numpy as np

root = pathlib.Path(__file__).resolve().parents[2] / "pkg" / "ranking"
root.mkdir(parents=True, exist_ok=True)
rng = np.random.default_rng(1922)
features = np.zeros((2048, 1922), dtype=np.float32)
features[:, :8] = rng.uniform(0, 1, (2048, 8))
features[:, 0] = rng.integers(0, 2, 2048)
for row in features:
    row[rng.integers(8, 1922, 12)] = 1
# Rank readiness/headroom/traffic above churn and excess metadata. Identity bins
# are present but deliberately have no synthetic preference for a particular name.
labels = (5*features[:, 0] + 2*features[:, 1] + 2*features[:, 2] + features[:, 3]
          - 2*features[:, 4] - features[:, 5] + features[:, 6] - features[:, 7])
pool = catboost.Pool(features, label=labels, group_id=np.repeat(np.arange(256), 8),
                     feature_names=["ready", "cpu_headroom", "memory_headroom", "traffic",
                                    "label_pressure", "restarts", "query_match", "deleting"]
                     + [f"identity_{i:04d}" for i in range(1914)])
model = catboost.CatBoostRanker(iterations=48, depth=4, loss_function="YetiRank",
                               random_seed=1922, thread_count=2, verbose=False, allow_writing_files=False)
model.fit(pool)
model.save_model(str(root / "model.json"), format="json", pool=pool)
document = json.loads((root / "model.json").read_text())
# Training timestamps and GUIDs add noise without changing inference.
document.pop("model_info", None)
(root / "model.json").write_text(json.dumps(document, separators=(",", ":")) + "\n")
samples = features[:8].tolist()
(root / "predictions.json").write_text(json.dumps({"catboost": catboost.__version__,
    "features": samples, "predictions": model.predict(features[:8]).tolist()}, separators=(",", ":")) + "\n")
print("trained", catboost.__version__, "features", features.shape[1], "trees", len(document["oblivious_trees"]))
