from __future__ import annotations

import asyncio
import logging
from collections.abc import AsyncIterator, Callable, Iterator
from concurrent.futures import CancelledError as ThreadCancelled
from contextlib import asynccontextmanager, contextmanager
from contextvars import ContextVar
from threading import Event, Lock
from time import monotonic

logger = logging.getLogger("uvicorn.error")

_work_cancelled: ContextVar[Event | None] = ContextVar("work_cancelled", default=None)


def check_cancelled() -> None:
    cancelled = _work_cancelled.get()
    if cancelled is not None and cancelled.is_set():
        raise ThreadCancelled()


class LazyModel[T]:
    """One constructor and one inference at a time per backend instance."""

    def __init__(self, load: Callable[[], T], instance: T | None = None, *, name: str = "model") -> None:
        self._construct = load
        self._name = name
        self._instance = instance
        self._lock = Lock()
        self._last_used = monotonic()
        self._reloadable = instance is None

    @contextmanager
    def use(self) -> Iterator[T]:
        with self._lock:
            check_cancelled()
            if self._instance is None:
                started = monotonic()
                try:
                    self._instance = self._construct()
                except Exception:
                    logger.info("model_load model=%s outcome=failed seconds=%.6f", self._name, monotonic() - started)
                    raise
                logger.info("model_load model=%s outcome=loaded seconds=%.6f", self._name, monotonic() - started)
            try:
                check_cancelled()
                yield self._instance
            finally:
                self._last_used = monotonic()

    def get(self) -> T:
        with self.use() as instance:
            return instance

    def evict_if_idle(self, seconds: float) -> bool:
        if not self._reloadable or not self._lock.acquire(blocking=False):
            return False
        try:
            if self._instance is None or monotonic() - self._last_used < seconds:
                return False
            self._instance = None
            logger.info("model_unload model=%s", self._name)
            return True
        finally:
            self._lock.release()


class ModelBusy(RuntimeError):
    def __init__(self, reason: str, detail: str) -> None:
        super().__init__(detail)
        self.reason = reason


class ModelJobs:
    """A shared execution slot plus a bounded, timed waiting room."""

    def __init__(self, max_waiting: int, wait_seconds: float) -> None:
        if max_waiting < 0 or wait_seconds <= 0:
            raise ValueError("model queue limits must be positive (queue length may be zero)")
        self._slot = asyncio.Semaphore(1)
        self._waiting = 0
        self._max_waiting = max_waiting
        self._wait_seconds = wait_seconds

    @asynccontextmanager
    async def reserve(self, operation: str = "other") -> AsyncIterator[None]:
        started = monotonic()
        if self._slot.locked():
            if self._waiting >= self._max_waiting:
                logger.info("model_queue operation=%s outcome=queue_full seconds=%.6f", operation, monotonic() - started)
                raise ModelBusy("queue_full", "model queue is full")
            self._waiting += 1
            try:
                async with asyncio.timeout(self._wait_seconds):
                    await self._slot.acquire()
            except TimeoutError as exc:
                logger.info("model_queue operation=%s outcome=queue_timeout seconds=%.6f", operation, monotonic() - started)
                raise ModelBusy("queue_timeout", "model queue wait expired") from exc
            finally:
                self._waiting -= 1
        else:
            await self._slot.acquire()
        try:
            logger.info("model_queue operation=%s outcome=admitted seconds=%.6f", operation, monotonic() - started)
            yield
        finally:
            self._slot.release()


async def run_model_work[T](fn: Callable[..., T], *args: object) -> T:
    cancelled = Event()

    def invoke() -> T:
        marker = _work_cancelled.set(cancelled)
        try:
            check_cancelled()
            return fn(*args)
        finally:
            _work_cancelled.reset(marker)

    worker = asyncio.create_task(asyncio.to_thread(invoke))
    try:
        return await asyncio.shield(worker)
    except asyncio.CancelledError:
        # Cancellation cannot preempt native code. Signal the next safe
        # boundary and keep the caller's slot until the thread has returned.
        cancelled.set()
        while not worker.done():
            try:
                await asyncio.wait({worker})
            except asyncio.CancelledError:
                continue
        if not worker.cancelled():
            worker.exception()
        raise
