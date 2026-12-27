"""Offline package checks for the LinkDesk non-root Android debug distribution."""

import argparse
import hashlib
import os
from pathlib import Path
import re
import struct
import subprocess
import zipfile


PROJECT = Path(__file__).resolve().parents[1]
ABIS = {"arm64-v8a", "x86_64", "armeabi-v7a", "x86"}
DIRECT_METHODS = {"Start", "StartWithRelay", "TalkStart", "ProbeFixedInvitation", "Poll", "Stop", "FileStart", "FilePoll", "FileCancel",
                  "VoiceStart", "VoiceState", "VoiceStop", "VoiceWrite", "VoiceRead",
                  "ClipboardStart", "ClipboardPoll", "ClipboardCancel"}


def check(ok, message):
    if not ok:
        raise ValueError(message)


def run(tool, *args, data=None):
    result = subprocess.run([str(tool), *map(str, args)], input=data, stdout=subprocess.PIPE,
                            stderr=subprocess.STDOUT, check=False)
    text = result.stdout.decode(errors="replace")
    check(result.returncode == 0, text)
    return text


def signer(build_tools, apk):
    text = run(build_tools / "apksigner.bat", "verify", "--print-certs", apk)
    # Build Tools may prefix this line with the signing scheme (V2 Signer, etc.).
    certs = set(re.findall(r"certificate SHA-256 digest:\s*([0-9a-fA-F]{64})\b", text))
    check(len(certs) == 1, "Expected one verified APK signing certificate")
    return certs.pop()


def check_loads(elf, is64, path):
    check(elf[:4] == b"\x7fELF" and elf[4:6] == bytes([2 if is64 else 1, 1]), f"Wrong ELF type {path}")
    start = struct.unpack_from("<Q" if is64 else "<I", elf, 32 if is64 else 28)[0]
    size, count = struct.unpack_from("<HH", elf, 54 if is64 else 42)
    loads = 0
    for i in range(count):
        pos = start + size * i
        if struct.unpack_from("<I", elf, pos)[0] != 1:
            continue
        loads += 1
        alignment = struct.unpack_from("<Q" if is64 else "<I", elf, pos + (48 if is64 else 28))[0]
        check(alignment >= (16384 if is64 else 4096), f"Invalid PT_LOAD alignment in {path}")
    check(loads, f"No loadable segments in {path}")


def check_libraries(apk, nm):
    bridge = PROJECT / "app/src/main/java/com/limelight/utils/LinkDeskDirect.java"
    declared = set(re.findall(r"\bnative\s+\w+\s+native(\w+)\s*\(", bridge.read_text(encoding="utf-8")))
    check(DIRECT_METHODS <= declared, "LinkDeskDirect is missing a required native declaration")
    with zipfile.ZipFile(apk) as archive:
        check(archive.testzip() is None, "Corrupt APK entry")
        names = archive.namelist()
        check(len(names) == len(set(names)), "Duplicate APK entries")
        check(not any(re.search(r"\.(?:jks|keystore|key|pem|p12|pfx|dat)$", n, re.I) for n in names),
              "Unexpected credential or device configuration file in APK")
        check({n.split("/")[1] for n in names if n.startswith("lib/")} == ABIS, "Unexpected ABI set")
        for abi in sorted(ABIS):
            is64 = abi in {"arm64-v8a", "x86_64"}
            libraries = ["linkdesk_direct", "moonlight-core", "linkdesk_iroh"]
            if is64:
                libraries.append("linkdesk_relay")
            for lib in libraries:
                path = f"lib/{abi}/lib{lib}.so"
                elf = archive.read(path)
                check_loads(elf, is64, path)
                if lib == "linkdesk_iroh":
                    check(struct.unpack_from("<H", elf, 16)[0] == 3 and
                          struct.unpack_from("<Q" if is64 else "<I", elf, 24)[0] != 0,
                          f"Expected a position independent executable in {abi}")
                if lib == "linkdesk_direct":
                    output = run(nm, "-D", "--defined-only", "-", data=elf)
                    exports = {s.split()[-1] for s in output.splitlines() if s.strip()}
                    for method in declared:
                        check(f"Java_com_limelight_utils_LinkDeskDirect_native{method}" in exports,
                              f"Missing direct method {method} in {abi}")
                del elf
            print(f"PASS {abi} native libraries, PT_LOAD alignment and {len(declared)} direct JNI methods")


def main():
    options = argparse.ArgumentParser(description=__doc__)
    options.add_argument("apk", type=Path, nargs="?",
                         default=PROJECT / "app/build/outputs/apk/nonRoot/debug/app-nonRoot-debug.apk")
    options.add_argument("--previous", type=Path)
    options.add_argument("--sdk", type=Path, default=os.getenv("ANDROID_SDK_ROOT") or os.getenv("ANDROID_HOME"))
    args = options.parse_args()
    if not args.sdk:
        options.error("Set ANDROID_SDK_ROOT or specify --sdk")
    source = (PROJECT / "app/build.gradle").read_text(encoding="utf-8")
    version = re.search(r'versionName\s+"([^"]+)"', source).group(1)
    code = re.search(r"versionCode\s*=\s*(\d+)", source).group(1)
    ndk = re.search(r'ndkVersion\s+"([^"]+)"', source).group(1)
    nm = args.sdk / "ndk" / ndk / "toolchains/llvm/prebuilt/windows-x86_64/bin/llvm-nm.exe"
    tools = args.sdk / "build-tools/37.0.0"
    apk = args.apk.resolve(strict=True)
    verified = signer(tools, apk)
    if args.previous:
        previous = args.previous.resolve(strict=True)
        check(signer(tools, previous) == verified, "APK signer has changed")
        old = run(tools / "aapt.exe", "dump", "badging", previous)
        old_code = re.search(r"package: name='app\.linkdesk\.remote\.debug' versionCode='(\d+)'", old)
        check(old_code and int(old_code.group(1)) < int(code), "Not an upgrade of the same app")
        print("PASS older package and matching signing certificate")
    manifest = run(tools / "aapt.exe", "dump", "badging", apk)
    check(f"package: name='app.linkdesk.remote.debug' versionCode='{code}' versionName='{version}'" in manifest,
          "APK does not match Gradle package metadata")
    for feature in ["camera", "microphone"]:
        check(f"uses-feature-not-required: name='android.hardware.{feature}'" in manifest,
              f"The APK must not require {feature} hardware")
    for permission in ["CAMERA", "RECORD_AUDIO"]:
        check(f"uses-permission: name='android.permission.{permission}'" in manifest,
              f"Missing permission declaration {permission}")
    run(tools / "zipalign.exe", "-c", "-P", 16, 4, apk)
    check_libraries(apk, nm)
    digest = hashlib.sha256()
    with apk.open("rb") as package:
        for chunk in iter(lambda: package.read(1024 * 1024), b""):
            digest.update(chunk)
    print(f"PASS LinkDesk Android {version} ({code})  SHA-256 {digest.hexdigest()}")


if __name__ == "__main__":
    main()
