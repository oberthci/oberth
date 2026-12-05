"""Count actual VM work, including rows filtered out before LIMIT, for the banner SQL."""
import json
import sqlite3
import sys

request = json.load(sys.stdin)
db = sqlite3.connect(":memory:")
db.execute("CREATE TABLE audit(id INTEGER PRIMARY KEY,resource_type TEXT,resource_id TEXT,action TEXT,details TEXT,actor TEXT,created_at TEXT)")
db.executescript(request["indexes"])
params = ("run", "node", "pod", 1, "native", request["limit"])
print("SQLite", sqlite3.sqlite_version)
for recorded in (True, False):
    for count in (100, 1000, 10000):
        db.execute("DELETE FROM audit")
        resume = {"NodeID": "node", "PodUID": "pod", "Cycle": {
            "Generation": 1, "NativeUID": "native", "Operation": "resume"}}
        if recorded:
            resume["FailedExit"] = 1
        db.execute("INSERT INTO audit(id,resource_type,resource_id,action,details,actor) VALUES(1,'run','run','run.assist',?,'operator')", (json.dumps(resume),))
        checkpoint = {"NodeID": "node", "PodUID": "pod", "Cycle": {
            "Generation": 1, "NativeUID": "native", "Operation": "checkpoint", "Exit": 0}}
        db.executemany("INSERT INTO audit(id,resource_type,resource_id,action,details,actor) VALUES(?,'run','run','run.assist',?,'operator')",
                       ((i + 2, json.dumps(checkpoint)) for i in range(count)))
        # Resumes without a recorded exit must not cause another residual scan.
        db.executemany("INSERT INTO audit(id,resource_type,resource_id,action,details,actor) VALUES(?,'run','run','run.assist',?,'operator')",
                       ((count + i + 2, json.dumps({k: v for k, v in resume.items()
                                                  if k != "FailedExit"})) for i in range(count)))
        ticks = [0]

        def progress():
            ticks[0] += 1
            return 0

        db.set_progress_handler(progress, 1)
        results = list(db.execute(request["query"], params))
        db.set_progress_handler(None, 0)
        assert len(results) == request["limit"] + int(recorded), len(results)
        assert (any(row[0] == 1 for row in results)) == recorded, results
        print(f"recorded={recorded}, {count} checkpoints/resumes: {ticks[0]} VM steps")
        assert ticks[0] < 2500, "banner work grows with cycle history"
