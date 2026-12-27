// Offline only. Compile with a C++17 compiler. No system audio APIs.
#include "../voice_echo.h"
#include <chrono>
#include <iostream>
#include <random>
#include <stdexcept>
#include <vector>

using Samples = std::vector<int16_t>;

Samples source(int seed) {
    std::mt19937 gen(seed);
    Samples pcm(160000);
    double v = 0;
    for (auto& sample : pcm) {
        v = v*.67 + (int(gen()%8001)-4000)*.85;
        sample = static_cast<int16_t>(v);
    }
    return pcm;
}

double value(const Samples& ref, int index) {
    int i = index/3;
    return ref[i] + (ref[i+1] - ref[i])*(index%3)/3.;
}

void check(bool ok) {
    if (!ok) throw std::runtime_error("voice echo check failed");
}

int main() {
    auto& echo = ldvoice::desktopEcho;
    const auto up = source(42), down = source(90), left = source(31), right = source(798);
    const int frames = 480;
    Samples audio(frames*2), background(frames*2);
    for (int pattern = 0; pattern <= 3; ++pattern) {
        echo.begin();
        double before = 0, after = 0;
        std::chrono::nanoseconds cost{};
        for (int t = 0; t < 144000; t += 160) {
            echo.reference(false, &up[t], 320);
            echo.reference(true, &down[t], 320);
            if (t < 12800) continue;
            int delayA = t < 64000 ? 3451 : 9602;
            int delayB = t < 96000 ? 1119 : 2900;
            for (int i=0; i<frames; ++i) {
                double a = (pattern & 1) ? value(up, (t-delayA)*3+i)*.75 : 0;
                double b = (pattern & 2) ? value(down, (t-delayB)*3+i)*.72 : 0;
                for (int c=0; c<2; ++c) {
                    int j = i*2+c;
                    background[j] = static_cast<int16_t>(value(c ? right : left, t*3+i)*.35);
                    audio[j] = static_cast<int16_t>(background[j] + (a+b)*(c ? .88 : 1.));
                    before += std::pow(audio[j]-background[j],2);
                }
            }
            auto start = std::chrono::steady_clock::now();
            echo.filter(audio.data(),frames,2,48000);
            cost += std::chrono::steady_clock::now() - start;
            for (int i=0; i<frames*2; ++i) after += std::pow(audio[i]-background[i],2);
        }
        echo.end();
        std::cout << "pattern=" << pattern << " reduction=" << 10*std::log10((1+before)/(1+after))
                  << "dB, CPU per 10ms block=" << cost.count()/820000. << " us" << std::endl;
        if (!pattern) check(after == 0);
        else check(before > after*(pattern == 3 ? 6 : 30));
        Samples unmodified = audio;
        echo.filter(audio.data(),frames,2,48000);
        check(audio == unmodified);
        echo.begin();
        echo.filter(audio.data(),frames,2,48000);
        echo.end();
        check(audio == unmodified);
    }
}
