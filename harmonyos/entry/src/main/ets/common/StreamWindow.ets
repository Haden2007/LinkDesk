// Statistics are local to one run of the video decoder. No peer identifiers,
// media, input, connection codes or timestamps are written to storage.
export class StreamSample {
  endMs: number = 0;
  elapsedMs: number = 0;
  frames: number = 0;
  rttMs: number = -1;
  hostMs: number = -1;
  gapMs: number = -1;
  bytes: number = 0;
  ticks: number = -1;

  setLatency(lanUs: number, hostMs: number, newVideo: boolean, tunnelMs?: number): void {
    // An unavailable tunnel sample must not fall back to the local proxy's RTT.
    this.rttMs = tunnelMs !== undefined ? tunnelMs : (lanUs > 0 ? lanUs / 1000 : -1);
    this.hostMs = newVideo && hostMs > 0 ? hostMs : -1;
  }
}

export class StreamWindow {
  private items: StreamSample[] = [];
  private skipPartial: boolean = false;

  reset(discardPending: boolean = false): void {
    this.items = [];
    this.skipPartial = discardPending;
  }

  add(s: StreamSample): void {
    if (this.skipPartial) {
      // This sample spans the reset tap. The next poll starts a fresh interval.
      this.skipPartial = false;
      return;
    }
    const previous = this.items.length > 0 ? this.items[this.items.length - 1].endMs : -1;
    if (!Number.isFinite(s.endMs) || !Number.isFinite(s.elapsedMs) ||
      s.elapsedMs < 250 || s.elapsedMs > 3000 || !Number.isFinite(s.frames) || s.frames < 0 ||
      !Number.isFinite(s.bytes) || s.bytes < 0) {
      this.reset();
      return;
    }
    // Suspension, clock changes or reset counters start a new measurement.
    if (previous >= 0 && previous !== s.endMs - s.elapsedMs) { this.reset(); }
    this.items.push(s);
    while (this.items.length > 0 && this.items[0].endMs - this.items[0].elapsedMs < s.endMs - 60000) {
      this.items.shift();
    }
  }

  private percentile(values: number[], part: number): string {
    if (values.length === 0) { return '—'; }
    const position = Math.ceil(part * values.length) - 1;
    return values[position].toFixed(1) + ' ms';
  }

  summary(): string {
    if (this.items.length === 0) { return '正在采集串流数据…'; }
    let duration: number = 0;
    let frames: number = 0;
    let bytes: number = 0;
    let ticks: number = 0;
    let synced: number = 0;
    let peak: number = -1;
    const rtt: number[] = [];
    const host: number[] = [];
    const start = this.items[0].endMs - this.items[0].elapsedMs;
    for (const item of this.items) {
      duration += item.elapsedMs;
      frames += item.frames;
      bytes += item.bytes;
      if (item.ticks >= 0 && Number.isFinite(item.ticks)) {
        ticks += item.ticks;
        synced += item.elapsedMs;
      }
      if (item.rttMs >= 0 && Number.isFinite(item.rttMs)) { rtt.push(item.rttMs); }
      if (item.hostMs >= 0 && Number.isFinite(item.hostMs)) { host.push(item.hostMs); }
      if (Number.isFinite(item.gapMs)) { peak = Math.max(peak, Math.min(item.gapMs, item.endMs - start)); }
    }
    rtt.sort((a: number, b: number): number => a - b);
    host.sort((a: number, b: number): number => a - b);
    const hz = synced > 0 ? (ticks * 1000 / synced).toFixed(1) + ' Hz' : '—';
    return '最近 ' + (duration / 1000).toFixed(1) + ' 秒\n' +
      '平均解码输出  ' + (frames * 1000 / duration).toFixed(1) + ' FPS\n' +
      '显示同步  ' + hz + '\n' +
      '平均视频码率  ' + (bytes * 0.008 / duration).toFixed(1) + ' Mbps\n' +
      '网络往返中位数  ' + this.percentile(rtt, 0.5) + '\n' +
      '网络往返 P95  ' + this.percentile(rtt, 0.95) + '\n' +
      '主机处理 P95  ' + this.percentile(host, 0.95) + '\n' +
      '最长解码间隔  ' + (peak >= 0 ? peak.toFixed(0) + ' ms' : '—');
  }
}
