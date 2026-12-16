// Only a verified offer can start or renew the online window. A host rotates
// its offer after disconnecting, so briefly recheck a single missing round.
export class FixedPresence {
  private verifiedAt: number = -1;
  private expiry: number = 0;
  private misses: number = 0;

  reset(): void {
    this.verifiedAt = -1;
    this.expiry = 0;
    this.misses = 0;
  }

  online(now: number): boolean {
    return this.verifiedAt >= 0 && now >= this.verifiedAt && now < this.expiry;
  }

  // Returns milliseconds until the next probe. After five failed attempts,
  // the device list's normal refresh takes over.
  observe(result: number, now: number): number {
    if (result > 0) {
      this.verifiedAt = now;
      this.expiry = now + 20000;
      this.misses = 0;
      // Leave room for two five-second requests before expiring the offer.
      return 9000;
    }
    this.misses++;
    if (result === -3 || result === -4 || !this.online(now)) {
      this.verifiedAt = -1;
    } else if (result === 0) {
      this.expiry = this.misses === 1 ? Math.min(this.expiry, now + 2000) : now;
    }
    return this.misses <= 5 ? this.misses * 400 : 0;
  }
}
