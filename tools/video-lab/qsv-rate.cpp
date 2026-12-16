// Exercise the host's actual FFmpeg build without a display or an audio source.
#include <algorithm>
#include <array>
#include <chrono>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <vector>
#include "linkdesk_rate.h"
extern "C" {
#include <libavcodec/avcodec.h>
}

static void check(int result, const char *stage) {
    if (result >= 0) return;
    char error[AV_ERROR_MAX_STRING_SIZE];
    av_strerror(result, error, sizeof(error));
    std::fprintf(stderr, "%s: %s\n", stage, error);
    std::exit(1);
}

int main(int argc, char **argv) {
    using Clock = std::chrono::steady_clock;
    constexpr int fps = 120, count = 240;
    const bool feedback = argc > 1 && !std::strcmp(argv[1], "--feedback");
    int phases = feedback ? 10 : 3;
    std::vector<int> targets(phases, 10000);
    linkdesk::rate_control controller;
    if (!feedback) targets[1] = 6000;
    const AVCodec *codec = avcodec_find_encoder_by_name("hevc_qsv");
    if (!codec) return 2;
    AVCodecContext *c = avcodec_alloc_context3(codec);
    c->width = 2560;
    c->height = 1600;
    c->pix_fmt = AV_PIX_FMT_NV12;
    c->time_base = {1, fps};
    c->framerate = {fps, 1};
    c->max_b_frames = 0;
    c->gop_size = 65535;
    c->flags = AV_CODEC_FLAG_CLOSED_GOP | AV_CODEC_FLAG_LOW_DELAY;
    c->strict_std_compliance = FF_COMPLIANCE_UNOFFICIAL;
    auto apply = [&](int kbps) {
        c->rc_max_rate = kbps * 1000;
        c->bit_rate = c->rc_max_rate - 1;
    };
    apply(targets[0]);
    AVDictionary *opts = nullptr;
    av_dict_set(&opts, "preset", "veryfast", 0);
    av_dict_set(&opts, "async_depth", "1", 0);
    av_dict_set(&opts, "forced_idr", "1", 0);
    av_dict_set(&opts, "low_delay_brc", "1", 0);
    av_dict_set(&opts, "low_power", "1", 0);
    check(avcodec_open2(c, codec, &opts), "open");
    av_dict_free(&opts);
    AVFrame *f = av_frame_alloc();
    f->width = c->width;
    f->height = c->height;
    f->format = c->pix_fmt;
    check(av_frame_get_buffer(f, 64), "allocate");
    AVPacket *pkt = av_packet_alloc();
    std::vector<int> bytes(phases), frames(phases);
    std::vector<unsigned char> texture(c->width * 2 * 128);
    unsigned rng = 73;
    for (auto &v : texture) {
        rng = rng * 1664525 + 1013904223;
        v = 16 + ((rng >> 24) % 220);
    }
    int output = 0;
    auto drain = [&]() {
        for (;;) {
            int ret = avcodec_receive_packet(c, pkt);
            if (ret == AVERROR(EAGAIN) || ret == AVERROR_EOF) break;
            check(ret, "receive");
            if (pkt->pts != output || output >= phases*count) std::exit(3);
            int phase = output / count;
            ++frames[phase];
            if (output % count >= 60) bytes[phase] += pkt->size;
            ++output;
            av_packet_unref(pkt);
        }
    };
    std::vector<double> times;
    for (int i = 0; i < count * phases; ++i) {
        if (feedback) {
            targets[i/count] = controller.tick(i, static_cast<int>(c->rc_max_rate/1000), i*1000/fps);
            // Feed reports only in the first two seconds. Keep one continuous
            // encoder alive during the subsequent cooldown and recovery.
            if (i < count && i%12 == 0) {
                std::array<char, 21> msg{};
                msg[3] = static_cast<char>(i);
                msg[11] = 8; msg[13] = 2; msg[15] = 5; msg[17] = 1; msg[18] = 25; msg[20] = 1;
                if (!controller.report({msg.data(), msg.size()})) return 5;
            }
        }
        if (i % count == 0) apply(targets[i/count]);
        check(av_frame_make_writable(f), "writable");
        f->pts = i;
        // Identical motion in each phase. Independently scroll horizontal strips.
        for (int y = 0; y < f->height; ++y) {
            int x = (i % count * (1+y/64)) % c->width;
            std::memcpy(f->data[0] + y*f->linesize[0], texture.data() + (y%128)*2*c->width + x, c->width);
        }
        std::memset(f->data[1], 128, f->linesize[1] * (f->height/2));
        auto before = Clock::now();
        check(avcodec_send_frame(c, f), "encode");
        drain();
        double ms = std::chrono::duration<double, std::milli>(Clock::now()-before).count();
        times.push_back(ms);
        if (i % count == 0) std::printf("frame=%d submit+drain=%.2f ms\n",i,ms);
    }
    check(avcodec_send_frame(c, nullptr), "flush");
    drain();
    for (int i=0; i<phases; ++i)
        std::printf("requested=%d kbps encoded=%.0f kbps frames=%d\n", targets[i],
            bytes[i] * 8.0 * fps / (count-60) / 1000, frames[i]);
    std::sort(times.begin(), times.end());
    std::printf("encode median=%.2f ms p95=%.2f ms\n",times[times.size()/2], times[95*times.size()/100]);
    av_packet_free(&pkt);
    av_frame_free(&f);
    avcodec_free_context(&c);
    if (feedback && (targets[1]!=8000 || targets[5]!=9000 || targets[8]!=10000)) return 6;
    return output == phases*count && bytes[feedback ? 3 : 1] <
        std::min(bytes[0],bytes.back())*(feedback ? 0.95 : 0.85) ? 0 : 4;
}
