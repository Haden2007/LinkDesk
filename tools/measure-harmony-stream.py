"""Measure LinkDesk video presentations on a connected HarmonyOS device using HDC."""
import argparse
from collections import Counter
import heapq
import json
import math
import re
import subprocess
import time


SURFACE = "streamSurfaceSurface"
STALL_NS = 50_000_000
MAX_REPORTED_STALLS = 8


def read_hdc(hdc, args):
    try:
        result = subprocess.run([hdc, *args], capture_output=True, timeout=5)
    except subprocess.TimeoutExpired as err:
        raise RuntimeError("HDC 在 5 秒内未响应") from err
    if result.returncode:
        raise RuntimeError("HDC 请求失败")
    return result.stdout.decode("utf-8", errors="replace")


def surface_history(text):
    records = []
    active = False
    for line in text.splitlines():
        header = re.fullmatch(r"\s*surface \[(.*?)\]:?\s*", line)
        if header:
            if active:
                break
            active = header[1] == SURFACE
            continue
        if active:
            match = re.fullmatch(r"\s*\d+:(\d+)\s*", line)
            if match and int(match[1]) > 0:
                records.append(int(match[1]))
    return sorted(set(records))


class FrameHistory:
    def __init__(self):
        self.origin = None
        self.last = None
        self.gaps = []
        self.stall_count = 0
        self.longest_stalls = []
        self.missing_ns = 0
        self.missing_windows = 0
        self.last_change = None
        self.second_end = None
        self.frames_this_second = 0
        self.complete_seconds = Counter()

    def start_continuous_history(self, stamp):
        self.last = stamp
        self.second_end = stamp + 1_000_000_000
        self.frames_this_second = 1

    def observe(self, stamps, wall):
        if not stamps:
            raise ValueError("未读到 LinkDesk 视频图层，请在设备上进入串流")
        if self.last is None:
            self.origin = stamps[-1]
            self.start_continuous_history(stamps[-1])
            self.last_change = wall
            return
        if stamps[-1] < self.last:
            raise ValueError("视频图层的时间戳已重置，请在同一次串流中重新测量")
        if stamps[-1] == self.last:
            return
        if self.last not in stamps:
            if stamps[0] <= self.last:
                raise ValueError("时间戳历史与上一次读取不一致")
            self.missing_ns += stamps[0] - self.last
            self.missing_windows += 1
            self.start_continuous_history(stamps[0])
        for stamp in stamps:
            if stamp > self.last:
                # Use half-open seconds on the device clock. A long presentation
                # gap can contain whole seconds in which nothing was displayed.
                if stamp >= self.second_end:
                    seconds = 1 + (stamp - self.second_end) // 1_000_000_000
                    self.complete_seconds[self.frames_this_second] += 1
                    if seconds > 1:
                        self.complete_seconds[0] += seconds - 1
                    self.second_end += seconds * 1_000_000_000
                    self.frames_this_second = 0
                self.frames_this_second += 1
                gap = stamp - self.last
                self.gaps.append(gap)
                if gap >= STALL_NS:
                    self.stall_count += 1
                    # Prefer the earliest occurrence when two gaps are equally long.
                    item = (gap, -self.last)
                    if len(self.longest_stalls) < MAX_REPORTED_STALLS:
                        heapq.heappush(self.longest_stalls, item)
                    else:
                        heapq.heappushpop(self.longest_stalls, item)
                self.last = stamp
        self.last_change = wall

    def result(self, wall):
        if not self.gaps:
            raise ValueError("观测期间没有显示新的视频帧")
        gaps = sorted(self.gaps)
        duration = sum(gaps) / 1e9
        return {
            "observed_seconds": round(duration, 3),
            "frame_intervals": len(gaps),
            "displayed_fps": round(len(gaps) / duration, 2),
            # Each key is a frame count, each value a number of complete observed seconds.
            "one_second_fps_histogram": dict(sorted(self.complete_seconds.items())),
            "p99_frame_interval_ms": round(gaps[math.ceil(.99 * len(gaps)) - 1] / 1e6, 2),
            "longest_frame_interval_ms": round(gaps[-1] / 1e6, 2),
            "first_presentation_timestamp_ns": self.origin,
            "stall_threshold_ms": STALL_NS // 1_000_000,
            "observed_stall_count": self.stall_count,
            "longest_observed_stalls": [
                {"start_offset_ms": round((-neg_start - self.origin) / 1e6, 3),
                 "duration_ms": round(gap / 1e6, 3)}
                for gap, neg_start in sorted(self.longest_stalls, reverse=True)
            ],
            "unobserved_seconds": round(self.missing_ns / 1e9, 3),
            "unobserved_windows": self.missing_windows,
            "seconds_since_last_observed_change": round(wall - self.last_change, 3),
        }


def measure(hdc, target, seconds):
    if not target:
        devices = [s.strip() for s in read_hdc(hdc, ["list", "targets"]).splitlines()
                   if s.strip() and not s.strip().startswith("[")]
        if len(devices) != 1:
            raise ValueError("请用 hdc list targets 核对设备连接。多台设备时请指定 --target")
        target = devices[0]
    query = ["-t", target, "shell", f'hidumper -s RenderService -a "{SURFACE} fps"']
    frames = FrameHistory()
    start = time.monotonic()
    while True:
        frames.observe(surface_history(read_hdc(hdc, query)), time.monotonic())
        left = seconds - (time.monotonic() - start)
        if left <= 0:
            break
        time.sleep(min(.6, left))
    end = time.monotonic()
    result = frames.result(end)
    result["wall_seconds"] = round(end - start, 3)
    screen = read_hdc(hdc, ["-t", target, "shell", 'hidumper -s RenderService -a "screen"'])
    result["active_refresh_rates_hz_at_end"] = sorted({
        int(hz) for hz in re.findall(r"activeMode:[^\n]*?refreshRate=(\d+)", screen)
    })
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--hdc", default="hdc", help="HDC 可执行文件路径")
    parser.add_argument("--target", help="已连接的鸿蒙设备标识")
    parser.add_argument("--seconds", type=int, default=60, help="观测秒数，默认 60")
    args = parser.parse_args()
    if args.seconds < 1:
        parser.error("--seconds 必须为正整数")
    try:
        print(json.dumps(measure(args.hdc, args.target, args.seconds), indent=2))
    except (OSError, ValueError, RuntimeError, subprocess.TimeoutExpired) as err:
        parser.exit(1, f"测量失败。{err}\n")
