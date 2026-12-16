// A sample is one poll of the current tunnel. In particular, don't derive
// missing packets from device-wide RX bytes or the frame rate of an idle PC.
export class VideoHealth {
  private previous: number = -1;
  private missing: number = 0;
  private samples: number = 0;
  private lossy: number = 0;
  private slow: number = 0;
  private lastWarning: number = -1;
  private warnings: number = 0;
  private lastSource: number = -1;
  private lastInput: number = 0;
  private lastPoll: number = -1;
  private incomplete: number = 0;
  private advice: number = 0;
  private validUntil: number = 0;

  // A frame discarded before the tunnel assigns packet numbers cannot
  // appear in loss(). Compare the source sequence at decoder input instead.
  frameGap(now: number, source: number, input: number): number {
    const elapsed = now - this.lastPoll;
    const previous = this.lastSource;
    const accepted = input - this.lastInput;
    this.lastPoll = now;
    this.lastSource = source;
    this.lastInput = input;
    if (input <= 0 || source < 0 || previous < 0 || accepted < 1 ||
      elapsed < 400 || elapsed > 2500) { return -1; }
    const count = (source - previous + 4294967296) % 4294967296;
    if (count < 20 || count < accepted || count > Math.ceil(elapsed * 0.3)) { return -1; }
    return (count - accepted) / count;
  }

  suggestedRate(now: number): number {
    return now < this.validUntil ? this.advice : 0;
  }

  loss(total: number, missing: number): number {
    const count = total - this.previous;
    const lost = missing - this.missing;
    const valid = this.previous >= 0 && count >= 100 && lost >= 0 && lost <= count;
    this.previous = total;
    this.missing = missing;
    return valid ? lost / count : -1;
  }

  warning(now: number, loss: number, hostMs: number, kbps: number, gap: number = -1): string {
    if (loss >= 0.03) { this.lossy++; }
    if (gap >= 0.03) { this.incomplete++; }
    if (hostMs > 100) { this.slow++; }
    this.samples++;
    if (this.samples < 5) { return ''; }
    const network = this.lossy >= 4;
    const skipped = this.incomplete >= 4;
    const host = this.slow >= 4;
    this.samples = 0;
    this.lossy = 0;
    this.incomplete = 0;
    this.slow = 0;
    if (network || (skipped && !host)) {
      const target = Math.max(5000, Math.round(kbps * 0.8 / 1000) * 1000);
      this.advice = target < kbps ? target : 0;
      this.validUntil = now + 30000;
    }
    if ((!network && !host && !skipped) || this.warnings >= 2 ||
      (this.lastWarning >= 0 && now - this.lastWarning < 20000)) {
      return '';
    }
    this.lastWarning = now;
    this.warnings++;
    if (!network && host) { return '电脑端处理耗时持续偏高，建议检查电脑负载'; }
    const reason = network ? '视频持续丢包' : '连续多秒有画面缺失';
    return this.advice > 0 ? reason + '，可在「操作 → 更多」选择下次使用 ' +
      (this.advice / 1000).toFixed(1) + ' Mbps' : reason + '，建议检查网络和电脑负载';
  }
}
