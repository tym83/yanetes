#!/usr/bin/env python3
"""Apply and verify compatibility fixes to the pinned upstream Tank reader."""
from pathlib import Path
from queue import Queue
from threading import Event, Thread
import importlib
import time

import yandextank.plugins.Bfg.reader as reader

path = Path(reader.__file__)
source = path.read_text()
changes = [
    ("rsplit('#', 1, expand=True)", "rsplit('#', n=1, expand=True)"),
    # Obtain the item before selecting the list. Otherwise __next__ can swap
    # self.records while this append still holds a reference to the old list.
    ("                self.records.append(self.results.get(block=False))",
     "                record = self.results.get(block=False)\n                with self.lock:\n                    self.records.append(record)"),
    # Closing the producer must not discard the final buffered responses.
    ("            self.thread.join()\n            raise StopIteration\n        with self.lock:",
     "            self.thread.join()\n        with self.lock:"),
    ("            return records_to_df(records)\n        return None",
     "            return records_to_df(records)\n        if self.closed.is_set():\n            raise StopIteration\n        return None"),
]
for old, new in changes:
    if source.count(old) == 1:
        source = source.replace(old, new)
    elif new not in source:
        raise SystemExit("unexpected Tank reader; review the pinned compatibility patch")
path.write_text(source)
reader = importlib.reload(reader)

# Exercise both the final drain and a producer/consumer interleaving. Every
# original response must occur exactly once in the resulting data frames.
for concurrent in (False, True):
    queue, closed = Queue(), Event()
    def produce():
        for i in range(250):
            queue.put({"send_ts": i, "interval_real": 10, "tag": str(i)})
            if concurrent:
                time.sleep(.0001)
        closed.set()
    if concurrent:
        stream = reader.BfgReader(queue, closed)
        worker = Thread(target=produce)
        worker.start()
    else:
        produce()
        stream = reader.BfgReader(queue, closed)
    seen = []
    for frame in stream:
        if frame is not None:
            seen.extend(frame.send_ts.tolist())
        time.sleep(.0001)
    if concurrent:
        worker.join()
    assert sorted(seen) == list(range(250)), (concurrent, len(seen))
print("Tank BFG reader: pandas compatibility, synchronized append and final drain verified")
