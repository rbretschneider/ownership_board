import os
import shutil
import stat
import tempfile
import time
import unittest
from pathlib import Path
from unittest import mock

from common import host

JOB = 'a' * 64
NOW = 1_800_000_000
DAY = 86400


def write(path, size=10, age_days=0):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(b'x' * size)
    stamp = NOW - age_days * DAY
    os.utime(path, (stamp, stamp))
    return path


def age(path, days):
    stamp = NOW - days * DAY
    for base, folders, files in os.walk(path):
        for name in folders + files:
            os.utime(os.path.join(base, name), (stamp, stamp))
    os.utime(path, (stamp, stamp))


class JanitorTests(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.root, ignore_errors=True)
        self.build = self.root/'builds'
        self.cache = self.root/'cache'
        self.build.mkdir()
        self.cache.mkdir()
        self.config = {'build_root': str(self.build), 'cache_root': str(self.cache), 'reserve_gib': 50}
        self.free = 500 * host.GIB
        self.lines = []

    def janitor(self, **config):
        janitor = host.Janitor(dict(self.config, **config), clock=lambda: NOW, log=self.lines.append)
        janitor.free = lambda: self.free
        return janitor

    def slot(self, number, days, repo='o__r-12345678'):
        slot = self.build/'runs'/f'slot{number}_{repo}'
        write(slot/'source'/'build'/'big.obj', 100)
        write(slot/'source'/'.git'/'index')
        age(slot, days)
        # Lock files are private to the build user, as reserve_slot creates them.
        lock = slot.with_name(slot.name+'.lock')
        host.FileLock(lock).create().close()
        os.utime(lock, (NOW - days * DAY, NOW - days * DAY))
        return slot, lock

    def test_removes_old_job_folders_and_keeps_recent_ones(self):
        old = self.build/f'{JOB}-1-abc'
        write(old/'000.log', age_days=4)
        age(old, 4)
        recent = self.build/f'{JOB}-2-def'
        write(recent/'000.log', age_days=1)
        age(recent, 1)
        other = self.build/'notes'
        write(other/'keep.txt', age_days=90)
        age(other, 90)
        self.janitor().run()
        self.assertFalse(old.exists())
        self.assertTrue(recent.exists())
        self.assertTrue(other.exists(), 'only job folders are the janitor\'s')

    def test_removes_parked_checkouts_after_a_week(self):
        parked = self.build/'runs'/f'slot1_o__r-12345678.broken-{JOB}-1-x'
        write(parked/'source'/'f', age_days=8)
        age(parked, 8)
        fresh = self.build/'runs'/f'slot2_o__r-12345678.broken-{JOB}-1-y'
        write(fresh/'source'/'f', age_days=2)
        age(fresh, 2)
        self.janitor().run()
        self.assertFalse(parked.exists())
        self.assertTrue(fresh.exists())

    def test_removes_idle_slots_but_not_recent_or_locked_ones(self):
        idle, _ = self.slot(1, 20)
        recent, _ = self.slot(2, 3)
        busy, busy_lock = self.slot(3, 30)
        holder = host.FileLock(busy_lock)
        self.assertTrue(holder.try_acquire())
        try:
            self.janitor().run()
        finally:
            holder.close()
        self.assertFalse(idle.exists())
        self.assertTrue(recent.exists())
        self.assertTrue(busy.exists(), 'a slot whose lock is held is in use')

    def test_lock_touch_counts_as_use(self):
        slot, lock = self.slot(1, 20)
        os.utime(lock, (NOW - DAY, NOW - DAY))
        self.janitor().run()
        self.assertTrue(slot.exists())

    def test_disk_pressure_evicts_least_recently_used_slots_until_above_reserve(self):
        oldest, _ = self.slot(1, 6)
        newer, _ = self.slot(2, 2)
        self.free = 10 * host.GIB
        janitor = self.janitor()
        original = janitor.remove
        def remove(path, reason):
            original(path, reason)
            self.free += 45 * host.GIB
        janitor.remove = remove
        janitor.run()
        self.assertFalse(oldest.exists())
        self.assertTrue(newer.exists(), 'eviction stops once the reserve is met')

    def test_cache_cap_evicts_whole_oldest_entries(self):
        archives = self.cache/'vcpkg-archives'
        old_zip = write(archives/'ab'/('ab' + '0' * 62 + '.zip'), 600, 10)
        new_zip = write(archives/'cd'/('cd' + '0' * 62 + '.zip'), 600, 1)
        package = self.cache/'nuget'/'some.package'
        write(package/'1.0'/'lib.dll', 300, 5)
        write(package/'1.0'/'pkg.nupkg', 300, 1)
        # Cap of 1 KiB: the 600-byte old archive goes, the package (newest file 1 day old) is one entry.
        self.janitor(cache_cap_gib=1500 / host.GIB).run()
        self.assertFalse(old_zip.exists())
        self.assertTrue(new_zip.exists())
        self.assertTrue((package/'1.0'/'lib.dll').exists(), 'a package is never split')

    def test_removes_read_only_git_objects(self):
        idle, _ = self.slot(1, 20)
        objects = write(idle/'source'/'.git'/'objects'/'aa'/'bb', 5, 20)
        os.chmod(objects, stat.S_IREAD)
        age(idle, 20)
        self.janitor().run()
        self.assertFalse(idle.exists())

    def test_never_follows_links_out_of_the_root(self):
        outside = self.root/'outside'
        write(outside/'precious.txt')
        link = self.build/f'{JOB}-1-link'
        try:
            os.symlink(outside, link, target_is_directory=True)
        except (OSError, NotImplementedError):
            self.skipTest('symlinks unavailable')
        self.janitor().run()
        self.assertTrue((outside/'precious.txt').exists())


class AgentLoopJanitorTests(unittest.TestCase):
    def loop(self, free):
        root = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, root, ignore_errors=True)
        loop = host.AgentLoop.__new__(host.AgentLoop)
        loop.config = {'build_root': str(root), 'cache_root': str(root), 'reserve_gib': 50}
        loop.active = {}
        loop.shutdown = host.threading.Event()
        loop.janitor_thread = None
        loop.next_janitor = 0
        loop.last_janitor = -host.math.inf
        return loop, free

    def test_runs_when_idle_and_blocks_claims_until_done(self):
        loop, _ = self.loop(None)
        gate = host.threading.Event()
        with mock.patch.object(host.Janitor, 'run', lambda self: gate.wait(5)):
            self.assertTrue(loop.janitor_busy(0))
            self.assertTrue(loop.janitor_busy(1), 'claims wait for the running janitor')
            gate.set()
            loop.janitor_thread.join(5)
        self.assertFalse(loop.janitor_busy(2), 'not due again for an hour')

    def test_skips_while_assignments_run(self):
        loop, _ = self.loop(None)
        loop.active = {'job': object()}
        with mock.patch.object(host.Janitor, 'run') as run:
            self.assertFalse(loop.janitor_busy(0))
        run.assert_not_called()

    def test_reruns_sooner_below_the_reserve(self):
        loop, _ = self.loop(None)
        with mock.patch.object(host.Janitor, 'run'), mock.patch.object(host, 'free_bytes', return_value=0):
            self.assertTrue(loop.janitor_busy(0))
            loop.janitor_thread.join(5)
            self.assertFalse(loop.janitor_busy(300))
            self.assertTrue(loop.janitor_busy(601))
            loop.janitor_thread.join(5)


if __name__ == '__main__':
    unittest.main()
