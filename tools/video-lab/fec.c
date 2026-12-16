// Replay tunnel erasure masks against the same nanors code built into MoonCore.
// Input: one character per shard, one line per block. 1 marks a missing shard.
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "rs.h"

enum { limit = 255, size = 1024 };
static unsigned char original[limit][size], replay[limit][size];

static int shard_count(const char *value) {
    char *end;
    long n = strtol(value, &end, 10);
    return *end || n < 1 || n >= limit ? 0 : (int)n;
}

int main(int argc, char **argv) {
    if (argc != 1 && argc != 3) return 5;
    int data_count = argc == 3 ? shard_count(argv[1]) : 32;
    int parity = argc == 3 ? shard_count(argv[2]) : 8;
    int total = data_count + parity;
    if (!data_count || !parity || total > limit) return 5;
    unsigned char *shards[limit], missing[limit];
    char line[limit + 4];
    reed_solomon *rs = reed_solomon_new(data_count, total - data_count);
    if (!rs) return 1;
    uint32_t seed = 123456;
    for (int i = 0; i < total; ++i) {
        shards[i] = original[i];
        for (int j = 0; j < size; ++j) {
            seed = seed * 1664525u + 1013904223u;
            original[i][j] = (unsigned char)(seed >> 24);
        }
    }
    if (reed_solomon_encode(rs, shards, total, size)) return 2;
    while (fgets(line, sizeof line, stdin)) {
        if (strspn(line, "01") != (size_t)total || line[total] != '\n') return 3;
        for (int i = 0; i < total; ++i) {
            shards[i] = replay[i];
            missing[i] = line[i] == '1';
            if (missing[i]) memset(shards[i], 0, size);
            else memcpy(shards[i], original[i], size);
        }
        if (reed_solomon_decode(rs, shards, missing, total, size)) putchar('0');
        else if (memcmp(replay, original, data_count * size)) return 4;
        else putchar('1');
    }
    reed_solomon_release(rs);
    return ferror(stdin) || ferror(stdout);
}
