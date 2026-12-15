#ifndef MOONLIGHT_OHOS_VIDEODEC_H
#define MOONLIGHT_OHOS_VIDEODEC_H

#include "Limelight.h"

#include <cstdint>
#include <string>

namespace videodec {

void SetSurfaceId(const std::string& surfaceId);
bool Setup(int videoFormat, int width, int height, int fps);
bool Submit(PDECODE_UNIT du);
uint64_t RenderedFrames();
uint64_t LastRenderUs();
int64_t LocalDecodeUs();
uint64_t TakePeakRenderGapUs();
enum class InputUpdate { Other, KeyTransition, KeyRepeat };
void NotifyInput(bool held, InputUpdate update);
void SetDisplayTiming(int64_t frameNs, int64_t nextFrameNs);
void Start();
void SetOutputOptions(bool fullRange, bool stretch);
void Stop();
void Cleanup();
bool IsReady();

} // namespace videodec

#endif
