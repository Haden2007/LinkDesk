// Windows desktop reconstruction experiment. No screen data is saved or sent.
// cl /EHsc /std:c++17 /O2 /utf-8 desktop_delta.cpp
#define NOMINMAX
#include <windows.h>
#include <dxgi1_2.h>
#include <d3d11.h>
#include <wrl/client.h>
#include <chrono>
#include <cstdio>
#include <cstring>
#include <memory>
#include <stdexcept>
#include <vector>

#pragma comment(lib, "d3d11.lib")
#pragma comment(lib, "dxgi.lib")
#pragma comment(lib, "user32.lib")
using Microsoft::WRL::ComPtr;
using Clock = std::chrono::steady_clock;

static void check(HRESULT result, const char* operation) {
    if (FAILED(result)) {
        std::fprintf(stderr, "%s: HRESULT %08lx\n", operation, static_cast<unsigned long>(result));
        throw std::runtime_error(operation);
    }
}

struct Device {
    ComPtr<ID3D11Device> device;
    ComPtr<ID3D11DeviceContext> context;
    explicit Device(IDXGIAdapter* adapter = nullptr) {
        check(D3D11CreateDevice(adapter, adapter ? D3D_DRIVER_TYPE_UNKNOWN : D3D_DRIVER_TYPE_HARDWARE,
              nullptr, 0, nullptr, 0, D3D11_SDK_VERSION, &device, nullptr, &context), "create D3D11 device");
    }
    ComPtr<ID3D11Texture2D> texture(UINT width, UINT height, DXGI_FORMAT format, bool cpuRead = false) const {
        D3D11_TEXTURE2D_DESC desc{};
        desc.Width = width;
        desc.Height = height;
        desc.MipLevels = desc.ArraySize = desc.SampleDesc.Count = 1;
        desc.Format = format;
        desc.Usage = cpuRead ? D3D11_USAGE_STAGING : D3D11_USAGE_DEFAULT;
        desc.CPUAccessFlags = cpuRead ? D3D11_CPU_ACCESS_READ : 0;
        ComPtr<ID3D11Texture2D> result;
        check(device->CreateTexture2D(&desc, nullptr, &result), "allocate texture");
        return result;
    }
};

struct Readback {
    const Device& gpu;
    ID3D11Texture2D* staging;
    D3D11_MAPPED_SUBRESOURCE data{};
    Readback(const Device& gpu, ID3D11Texture2D* staging, ID3D11Texture2D* source)
        : gpu(gpu), staging(staging) {
        gpu.context->CopyResource(staging, source);
        check(gpu.context->Map(staging, 0, D3D11_MAP_READ, 0, &data), "read back pixels");
    }
    ~Readback() { gpu.context->Unmap(staging, 0); }
    const BYTE* row(UINT y) const { return static_cast<const BYTE*>(data.pData) + size_t(y) * data.RowPitch; }
};

struct Patch { RECT rect; std::vector<BYTE> pixels; };
struct Update {
    std::vector<DXGI_OUTDUPL_MOVE_RECT> moves;
    std::vector<Patch> patches;
    void addPixels(const RECT& rect, const Readback& source, UINT pixelBytes) {
        const size_t pitch = size_t(rect.right - rect.left) * pixelBytes;
        Patch patch{rect, {}};
        patch.pixels.reserve(pitch * (rect.bottom - rect.top));
        for (LONG y = rect.top; y < rect.bottom; ++y) {
            const BYTE* start = source.row(y) + size_t(rect.left) * pixelBytes;
            patch.pixels.insert(patch.pixels.end(), start, start + pitch);
        }
        patches.push_back(std::move(patch));
    }
};

// All move sources refer to the previous frame, including mutually overlapping moves.
// This portion has no access to the capture texture or its CPU readback.
struct Receiver {
    Device gpu;
    UINT pixelBytes;
    ComPtr<ID3D11Texture2D> current, previous, staging;
    Receiver(UINT width, UINT height, DXGI_FORMAT format)
        : pixelBytes(format == DXGI_FORMAT_R16G16B16A16_FLOAT ? 8 : 4),
          current(gpu.texture(width, height, format)), previous(gpu.texture(width, height, format)),
          staging(gpu.texture(width, height, format, true)) {}
    void apply(const Update& update) {
        if (!update.moves.empty()) gpu.context->CopyResource(previous.Get(), current.Get());
        for (const auto& move : update.moves) {
            const auto& dst = move.DestinationRect;
            const UINT x = UINT(move.SourcePoint.x), y = UINT(move.SourcePoint.y);
            const D3D11_BOX src{x, y, 0, x + UINT(dst.right - dst.left), y + UINT(dst.bottom - dst.top), 1};
            gpu.context->CopySubresourceRegion(current.Get(), 0, dst.left, dst.top, 0, previous.Get(), 0, &src);
        }
        for (const auto& patch : update.patches) {
            const auto& r = patch.rect;
            const D3D11_BOX dst{UINT(r.left), UINT(r.top), 0, UINT(r.right), UINT(r.bottom), 1};
            gpu.context->UpdateSubresource(current.Get(), 0, &dst, patch.pixels.data(), (r.right - r.left) * pixelBytes, 0);
        }
    }
};

static void checkMoves() {
    Receiver receiver(4, 1, DXGI_FORMAT_B8G8R8A8_UNORM);
    unsigned original[] = {1, 2, 3, 4};
    receiver.gpu.context->UpdateSubresource(receiver.current.Get(), 0, nullptr, original, sizeof(original), 0);
    Update update;
    update.moves = {{{0, 0}, {2, 0, 4, 1}}, {{2, 0}, {0, 0, 2, 1}}};
    update.patches.push_back({{1, 0, 2, 1}, {9, 0, 0, 0}});
    receiver.apply(update);
    Readback result(receiver.gpu, receiver.staging.Get(), receiver.current.Get());
    unsigned expected[] = {3, 9, 1, 2};
    if (std::memcmp(result.row(0), expected, sizeof(expected))) throw std::runtime_error("overlapping move replay");
}

static void primaryMonitor(ComPtr<IDXGIAdapter1>& adapter, ComPtr<IDXGIOutput1>& output) {
    auto primary = MonitorFromPoint({0, 0}, MONITOR_DEFAULTTOPRIMARY);
    ComPtr<IDXGIFactory1> factory;
    check(CreateDXGIFactory1(IID_PPV_ARGS(&factory)), "create DXGI factory");
    for (UINT i = 0;; ++i) {
        ComPtr<IDXGIAdapter1> candidate;
        HRESULT hr = factory->EnumAdapters1(i, &candidate);
        if (hr == DXGI_ERROR_NOT_FOUND) break;
        check(hr, "enumerate adapter");
        for (UINT j = 0;; ++j) {
            ComPtr<IDXGIOutput> port;
            hr = candidate->EnumOutputs(j, &port);
            if (hr == DXGI_ERROR_NOT_FOUND) break;
            check(hr, "enumerate output");
            DXGI_OUTPUT_DESC desc{};
            check(port->GetDesc(&desc), "get display");
            if (desc.AttachedToDesktop && desc.Monitor == primary) {
                check(port.As(&output), "query output duplication");
                adapter = candidate;
                return;
            }
        }
    }
    throw std::runtime_error("no primary desktop output");
}

// A non-activating moving window makes the test repeatable on an otherwise idle desktop.
struct SampleWindow {
    HWND window = nullptr;
    explicit SampleWindow(bool show) {
        if (!show) return;
        window = CreateWindowExW(WS_EX_TOPMOST | WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE, L"STATIC",
            L"LinkDesk GPU reconstruction test", WS_POPUP | WS_BORDER | SS_CENTER | SS_CENTERIMAGE,
            80, 100, 320, 64, nullptr, nullptr, GetModuleHandleW(nullptr), nullptr);
        if (!window) throw std::runtime_error("create test window");
        ShowWindow(window, SW_SHOWNOACTIVATE);
        UpdateWindow(window);
    }
    void step(unsigned index) const {
        if (!window) return;
        SetWindowPos(window, nullptr, 80 + int(index % 25) * 6, 100, 0, 0,
                     SWP_NOZORDER | SWP_NOSIZE | SWP_NOACTIVATE);
        MSG msg{};
        while (PeekMessageW(&msg, nullptr, 0, 0, PM_REMOVE)) {
            TranslateMessage(&msg);
            DispatchMessageW(&msg);
        }
    }
    ~SampleWindow() { if (window) DestroyWindow(window); }
};

static void verifyDesktop(bool showSample) {
    ComPtr<IDXGIAdapter1> adapter;
    ComPtr<IDXGIOutput1> output;
    primaryMonitor(adapter, output);
    Device host(adapter.Get());
    ComPtr<IDXGIOutputDuplication> capture;
    check(output->DuplicateOutput(host.device.Get(), &capture), "duplicate desktop");
    DXGI_OUTDUPL_DESC desc{};
    capture->GetDesc(&desc);
    std::fprintf(stderr, "Duplication mode %ux%u, format %d, rotation %d\n",
        desc.ModeDesc.Width, desc.ModeDesc.Height, int(desc.ModeDesc.Format), int(desc.Rotation));
    if (desc.Rotation != DXGI_MODE_ROTATION_IDENTITY && desc.Rotation != DXGI_MODE_ROTATION_UNSPECIFIED)
        throw std::runtime_error("probe requires an unrotated display");
    DXGI_FORMAT format = DXGI_FORMAT_UNKNOWN;
    UINT width = 0, height = 0, pixelBytes = 0;
    ComPtr<ID3D11Texture2D> staging;
    std::unique_ptr<Receiver> receiver;
    unsigned frames = 0;
    size_t moves = 0, patches = 0, patchBytes = 0;
    SampleWindow sample(showSample);
    const auto stop = Clock::now() + std::chrono::seconds(5);
    unsigned iteration = 0;
    while (Clock::now() < stop && frames < 90) {
        sample.step(++iteration);
        DXGI_OUTDUPL_FRAME_INFO info{};
        ComPtr<IDXGIResource> resource;
        auto hr = capture->AcquireNextFrame(200, &info, &resource);
        if (hr == DXGI_ERROR_WAIT_TIMEOUT) continue;
        check(hr, "acquire desktop");
        struct Lease {
            IDXGIOutputDuplication* capture;
            ~Lease() { capture->ReleaseFrame(); }
        } lease{capture.Get()};
        if (frames && !info.LastPresentTime.QuadPart) continue;
        ComPtr<ID3D11Texture2D> source;
        check(resource.As(&source), "get desktop texture");
        D3D11_TEXTURE2D_DESC actualDesc{};
        source->GetDesc(&actualDesc);
        if (!receiver) {
            format = actualDesc.Format;
            if (format != DXGI_FORMAT_B8G8R8A8_UNORM && format != DXGI_FORMAT_R16G16B16A16_FLOAT &&
                format != DXGI_FORMAT_R10G10B10A2_UNORM && format != DXGI_FORMAT_R8G8B8A8_UNORM)
                throw std::runtime_error("unrecognized desktop texture format");
            width = actualDesc.Width;
            height = actualDesc.Height;
            staging = host.texture(width, height, format, true);
            receiver = std::make_unique<Receiver>(width, height, format);
            pixelBytes = receiver->pixelBytes;
            std::fprintf(stderr, "Captured texture %ux%u, format %d\n", width, height, int(format));
        } else if (actualDesc.Format != format || actualDesc.Width != width || actualDesc.Height != height) {
            throw std::runtime_error("desktop mode changed");
        }
        Readback reference(host, staging.Get(), source.Get());
        Update update;
        if (!frames) {
            update.addPixels({0, 0, LONG(width), LONG(height)}, reference, pixelBytes);
        } else if (info.TotalMetadataBufferSize) {
            UINT used = 0;
            update.moves.resize((info.TotalMetadataBufferSize + sizeof(DXGI_OUTDUPL_MOVE_RECT) - 1) / sizeof(DXGI_OUTDUPL_MOVE_RECT));
            check(capture->GetFrameMoveRects(info.TotalMetadataBufferSize, update.moves.data(), &used), "read move rectangles");
            update.moves.resize(used / sizeof(DXGI_OUTDUPL_MOVE_RECT));
            std::vector<RECT> dirty((info.TotalMetadataBufferSize + sizeof(RECT) - 1) / sizeof(RECT));
            check(capture->GetFrameDirtyRects(info.TotalMetadataBufferSize, dirty.data(), &used), "read dirty rectangles");
            dirty.resize(used / sizeof(RECT));
            for (const auto& r : dirty) {
                if (r.left < 0 || r.top < 0 || r.right <= r.left || r.bottom <= r.top ||
                    UINT(r.right) > width || UINT(r.bottom) > height)
                    throw std::runtime_error("invalid dirty rectangle");
                update.addPixels(r, reference, pixelBytes);
            }
        }
        receiver->apply(update);
        Readback actual(receiver->gpu, receiver->staging.Get(), receiver->current.Get());
        for (UINT y = 0; y < height; ++y) {
            if (std::memcmp(reference.row(y), actual.row(y), size_t(width) * pixelBytes)) {
                std::fprintf(stderr, "mismatch at frame %u row %u\n", frames, y);
                throw std::runtime_error("reconstruction differs");
            }
        }
        ++frames;
        moves += update.moves.size();
        patches += update.patches.size();
        for (const auto& patch : update.patches) patchBytes += patch.pixels.size();
    }
    if (frames < 2) throw std::runtime_error("insufficient changed desktop frames; repeat with a moving window");
    std::printf("%ux%u: %u desktop images byte-identical, %zu moves, %zu patches\n", width, height, frames, moves, patches);
    std::printf("%zu raw patch bytes (including first frame), %llu raw full-frame bytes\n",
        patchBytes, static_cast<unsigned long long>(pixelBytes) * width * height * frames);
}

int main(int argc, char** argv) {
    try {
        if (argc == 2 && (!std::strcmp(argv[1], "--desktop") || !std::strcmp(argv[1], "--demo"))) {
            checkMoves();
            verifyDesktop(!std::strcmp(argv[1], "--demo"));
            return 0;
        }
        if (argc == 2 && !std::strcmp(argv[1], "--test-moves")) {
            checkMoves();
            std::puts("overlapping moves and dirty overwrite passed");
            return 0;
        }
        std::fputs("Usage: desktop_delta --desktop | --demo | --test-moves\n", stderr);
        return 2;
    } catch (const std::exception& e) {
        std::fprintf(stderr, "%s\n", e.what());
        return 1;
    }
}
