// Windows command-rendering experiment. The sender needs no graphics device.
// Build with an x64 MSVC developer prompt: cl /EHsc /std:c++17 /utf-8 scene.cpp
#include <windows.h>
#include <d3d11.h>
#include <d3dcompiler.h>
#include <dxgi.h>
#include <wrl/client.h>
#include <fcntl.h>
#include <io.h>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <stdexcept>
#include <vector>

#pragma comment(lib, "d3d11.lib")
#pragma comment(lib, "d3dcompiler.lib")
using Microsoft::WRL::ComPtr;

struct Header { char magic[4]; uint32_t version, vertices, frames; };
struct Vertex { float x, y, r, g, b; };
struct Transform { float cosine, sine, x, y; };
static_assert(sizeof(Header) == 16 && sizeof(Vertex) == 20 && sizeof(Transform) == 16);

void checked(HRESULT hr, const char* stage) {
    if (FAILED(hr)) {
        fprintf(stderr, "%s: HRESULT 0x%08lx\n", stage, static_cast<unsigned long>(hr));
        throw std::runtime_error(stage);
    }
}

void writeBytes(const void* data, size_t bytes) {
    if (fwrite(data, 1, bytes, stdout) != bytes) throw std::runtime_error("write failed");
}
void readBytes(void* data, size_t bytes) {
    if (fread(data, 1, bytes, stdin) != bytes) throw std::runtime_error("truncated scene");
}

void sendScene() {
    const Vertex mesh[] = {{-.35f,-.2f,1,0,0}, {0,.4f,0,1,0}, {.35f,-.2f,0,0,1}};
    const Header h = {{'L','D','G','1'}, 1, 3, 180};
    writeBytes(&h, sizeof(h));
    writeBytes(mesh, sizeof(mesh));
    for (uint32_t i = 0; i < h.frames; ++i) {
        float phase = i * .03f;
        const Transform t = {std::cos(phase), std::sin(phase), .45f*std::sin(phase), 0};
        writeBytes(&t, sizeof(t));
    }
}

const char shader[] = R"(
cbuffer Frame { float4 transform; };
struct Output { float4 pos: SV_Position; float3 color: COLOR; };
Output vs(float2 pos: POSITION, float3 color: COLOR) {
    Output v;
    float2 rotated = float2(pos.x*transform.x-pos.y*transform.y, pos.x*transform.y+pos.y*transform.x);
    v.pos = float4(rotated + transform.zw, 0, 1);
    v.color = color;
    return v;
}
float4 ps(Output v): SV_Target { return float4(v.color, 1); }
)";

ComPtr<ID3DBlob> compile(const char* name, const char* target) {
    ComPtr<ID3DBlob> bytes, error;
    checked(D3DCompile(shader, sizeof(shader)-1, nullptr, nullptr, nullptr, name, target,
                       D3DCOMPILE_ENABLE_STRICTNESS, 0, &bytes, &error), name);
    return bytes;
}

void renderScene() {
    Header h;
    readBytes(&h, sizeof(h));
    if (memcmp(h.magic,"LDG1",4) || h.version != 1 || h.vertices < 3 ||
        h.vertices > 65535 || h.vertices % 3 || !h.frames || h.frames > 36000)
        throw std::runtime_error("invalid scene header");
    std::vector<Vertex> vertices(h.vertices);
    readBytes(vertices.data(), vertices.size()*sizeof(Vertex));
    for (const auto& v : vertices) {
        if (!std::isfinite(v.x) || !std::isfinite(v.y) || !std::isfinite(v.r) ||
            !std::isfinite(v.g) || !std::isfinite(v.b)) throw std::runtime_error("invalid vertex");
    }

    ComPtr<ID3D11Device> device;
    ComPtr<ID3D11DeviceContext> context;
    checked(D3D11CreateDevice(nullptr, D3D_DRIVER_TYPE_HARDWARE, nullptr, 0, nullptr, 0,
            D3D11_SDK_VERSION, &device, nullptr, &context), "create hardware device");
    ComPtr<IDXGIDevice> dxgi;
    ComPtr<IDXGIAdapter> adapter;
    DXGI_ADAPTER_DESC desc{};
    checked(device.As(&dxgi), "query DXGI"); checked(dxgi->GetAdapter(&adapter), "adapter");
    checked(adapter->GetDesc(&desc), "adapter description");
    fprintf(stderr, "GPU: %ls\n", desc.Description);

    constexpr UINT width = 1280, height = 720;
    D3D11_TEXTURE2D_DESC tex{};
    tex.Width=width; tex.Height=height; tex.MipLevels=tex.ArraySize=1;
    tex.Format=DXGI_FORMAT_R8G8B8A8_UNORM; tex.SampleDesc.Count=1; tex.BindFlags=D3D11_BIND_RENDER_TARGET;
    ComPtr<ID3D11Texture2D> output, readback;
    checked(device->CreateTexture2D(&tex,nullptr,&output), "render texture");
    ComPtr<ID3D11RenderTargetView> view;
    checked(device->CreateRenderTargetView(output.Get(),nullptr,&view), "render target");
    tex.BindFlags=0; tex.Usage=D3D11_USAGE_STAGING; tex.CPUAccessFlags=D3D11_CPU_ACCESS_READ;
    checked(device->CreateTexture2D(&tex,nullptr,&readback), "readback texture");
    context->OMSetRenderTargets(1,view.GetAddressOf(),nullptr);
    const D3D11_VIEWPORT viewport={0,0,float(width),float(height),0,1};
    context->RSSetViewports(1,&viewport);

    auto vsCode=compile("vs","vs_4_0"), psCode=compile("ps","ps_4_0");
    ComPtr<ID3D11VertexShader> vs;
    ComPtr<ID3D11PixelShader> ps;
    checked(device->CreateVertexShader(vsCode->GetBufferPointer(),vsCode->GetBufferSize(),nullptr,&vs),"vertex shader");
    checked(device->CreatePixelShader(psCode->GetBufferPointer(),psCode->GetBufferSize(),nullptr,&ps),"pixel shader");
    const D3D11_INPUT_ELEMENT_DESC fields[] = {
        {"POSITION",0,DXGI_FORMAT_R32G32_FLOAT,0,0,D3D11_INPUT_PER_VERTEX_DATA,0},
        {"COLOR",0,DXGI_FORMAT_R32G32B32_FLOAT,0,8,D3D11_INPUT_PER_VERTEX_DATA,0}};
    ComPtr<ID3D11InputLayout> layout;
    checked(device->CreateInputLayout(fields,2,vsCode->GetBufferPointer(),vsCode->GetBufferSize(),&layout),"input layout");
    context->IASetInputLayout(layout.Get());
    context->IASetPrimitiveTopology(D3D11_PRIMITIVE_TOPOLOGY_TRIANGLELIST);
    context->VSSetShader(vs.Get(),nullptr,0);
    context->PSSetShader(ps.Get(),nullptr,0);
    D3D11_BUFFER_DESC buffer{};
    buffer.ByteWidth=UINT(vertices.size()*sizeof(Vertex)); buffer.Usage=D3D11_USAGE_IMMUTABLE;
    buffer.BindFlags=D3D11_BIND_VERTEX_BUFFER;
    D3D11_SUBRESOURCE_DATA data{}; data.pSysMem=vertices.data();
    ComPtr<ID3D11Buffer> geometry, frame;
    checked(device->CreateBuffer(&buffer,&data,&geometry),"geometry");
    const UINT stride=sizeof(Vertex), offset=0;
    context->IASetVertexBuffers(0,1,geometry.GetAddressOf(),&stride,&offset);
    buffer.ByteWidth=sizeof(Transform); buffer.Usage=D3D11_USAGE_DEFAULT; buffer.BindFlags=D3D11_BIND_CONSTANT_BUFFER;
    checked(device->CreateBuffer(&buffer,nullptr,&frame),"transform");
    context->VSSetConstantBuffers(0,1,frame.GetAddressOf());

    const float black[4]={0,0,0,1};
    for (uint32_t i=0; i<h.frames; ++i) {
        Transform t;
        readBytes(&t,sizeof(t));
        if (!std::isfinite(t.cosine) || !std::isfinite(t.sine) || !std::isfinite(t.x) || !std::isfinite(t.y))
            throw std::runtime_error("invalid transform");
        context->UpdateSubresource(frame.Get(),0,nullptr,&t,0,0);
        context->ClearRenderTargetView(view.Get(),black);
        context->Draw(h.vertices,0);
        if (i==0 || i==h.frames/2 || i==h.frames-1) {
            context->CopyResource(readback.Get(),output.Get());
            D3D11_MAPPED_SUBRESOURCE mapped{};
            checked(context->Map(readback.Get(),0,D3D11_MAP_READ,0,&mapped),"read pixels");
            uint32_t occupied=0;
            uint64_t xTotal=0;
            for (UINT y=0; y<height; ++y) {
                const auto row=reinterpret_cast<const uint32_t*>(static_cast<const uint8_t*>(mapped.pData)+y*mapped.RowPitch);
                for (UINT x=0; x<width; ++x) if ((row[x]&0xffffff)!=0) { ++occupied; xTotal+=x; }
            }
            context->Unmap(readback.Get(),0);
            fprintf(stderr,"frame %u: %u colored pixels, centroid x %.2f\n",i,occupied,
                    occupied ? double(xTotal)/occupied : -1.0);
        }
    }
    if (fgetc(stdin)!=EOF) throw std::runtime_error("trailing bytes");
    fprintf(stderr,"rendered %u frames at %ux%u from %zu command bytes\n",h.frames,width,height,
            sizeof(Header)+sizeof(Vertex)*h.vertices+sizeof(Transform)*h.frames);
}

int main(int argc, char** argv) {
    try {
        if (argc==2 && !strcmp(argv[1],"--send")) {
            _setmode(_fileno(stdout),_O_BINARY); sendScene(); return fflush(stdout)==0 ? 0 : 1;
        }
        if (argc==2 && !strcmp(argv[1],"--render")) {
            _setmode(_fileno(stdin),_O_BINARY); renderScene(); return 0;
        }
        fprintf(stderr,"Usage: scene --send | scene --render\n"); return 2;
    } catch (const std::exception& e) { fprintf(stderr,"%s\n",e.what()); return 1; }
}
