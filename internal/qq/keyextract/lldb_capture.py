#!/usr/bin/env python3
"""
lldb_capture.py — Capture macOS NTQQ SQLCipher passphrases via LLDB.

Runs inside macOS /usr/bin/lldb's built-in Python 3 runtime (no pip, no Frida,
no third-party packages). Never prints key bytes to stdout or stderr: captured
candidates are written atomically to a 0600 JSON file specified by
CHATVAULT_QQ_OUT.
"""

import bisect
import json
import os
import signal
import struct
import sys
import time

import lldb


def _atomic_write_keys(out_path, keys):
    payload = json.dumps({"keys": keys}, indent=2) + "\n"
    tmp = out_path + ".tmp"
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    try:
        os.write(fd, payload.encode("utf-8"))
    finally:
        os.close(fd)
    os.replace(tmp, out_path)


def _find_offset_fallback(bin_path, arch_name):
    """Fallback pure-Python Mach-O offset resolver for newly hot-updated wrapper.node."""
    want_cpu = 0x0100000C if "arm64" in arch_name else 0x01000007
    with open(bin_path, "rb") as f:
        data = f.read()
    if len(data) < 32:
        return None
    magic_be = struct.unpack_from(">I", data, 0)[0]
    if magic_be == 0xCAFEBABE:
        nfat = struct.unpack_from(">I", data, 4)[0]
        sl = None
        for i in range(nfat):
            cputype, _, off, size, _ = struct.unpack_from(">IIIII", data, 8 + i * 20)
            if cputype == want_cpu:
                sl = data[off : off + size]
                break
        if sl is None:
            return None
    else:
        sl = data
    if struct.unpack_from("<I", sl, 0)[0] != 0xFEEDFACF:
        return None
    _, _, _, _, ncmds, _, _, _ = struct.unpack_from("<IIIIIIII", sl, 0)
    pos = 32
    text_sec = None
    cstring_sec = None
    func_starts = None
    text_vmaddr = 0
    for _ in range(ncmds):
        cmd, cmdsize = struct.unpack_from("<II", sl, pos)
        if cmd == 0x19:  # LC_SEGMENT_64
            segname = sl[pos + 8 : pos + 24].rstrip(b"\x00").decode("ascii", "ignore")
            vmaddr, _, _, _, _, _, nsects, _ = struct.unpack_from("<QQQQIIII", sl, pos + 24)
            if segname == "__TEXT":
                text_vmaddr = vmaddr
                spos = pos + 72
                for _ in range(nsects):
                    sname = sl[spos : spos + 16].rstrip(b"\x00").decode("ascii", "ignore")
                    saddr, ssize, soff = struct.unpack_from("<QQI", sl, spos + 32)
                    if sname == "__text":
                        text_sec = (saddr, ssize, soff)
                    elif sname == "__cstring":
                        cstring_sec = (saddr, ssize, soff)
                    spos += 80
        elif cmd == 0x26:  # LC_FUNCTION_STARTS
            doff, dsize = struct.unpack_from("<II", sl, pos + 8)
            func_starts = (doff, dsize)
        pos += cmdsize
    if not text_sec or not cstring_sec or not func_starts:
        return None
    starts = []
    p, end = func_starts[0], func_starts[0] + func_starts[1]
    cur = text_vmaddr
    while p < end:
        val, shift = 0, 0
        while p < end:
            b = sl[p]
            p += 1
            val |= (b & 0x7F) << shift
            if not (b & 0x80):
                break
            shift += 7
        if val == 0 and starts:
            break
        cur += val
        starts.append(cur)
    cs = sl[cstring_sec[2] : cstring_sec[2] + cstring_sec[1]]
    taddr, tsize, toff = text_sec
    tbytes = sl[toff : toff + tsize]
    for needle in (b"nt_sqlite3_key_v2: db=%p zDb=%s\x00", b"nt_sqlite3_key_v2: no key provided\x00"):
        idx = cs.find(needle)
        if idx < 0:
            continue
        str_va = cstring_sec[0] + idx
        if want_cpu == 0x0100000C:
            target_page = str_va & ~0xFFF
            target_off = str_va & 0xFFF
            for k in range(0, len(tbytes) - 8, 4):
                insn = struct.unpack_from("<I", tbytes, k)[0]
                if (insn & 0x9F000000) == 0x90000000:
                    imm = (((insn >> 5) & 0x7FFFF) << 2) | ((insn >> 29) & 0x3)
                    if imm & (1 << 20):
                        imm -= 1 << 21
                    pc = taddr + k
                    if ((pc & ~0xFFF) + (imm << 12)) == target_page:
                        rd = insn & 0x1F
                        for j in range(1, 9):
                            if k + j * 4 + 4 > len(tbytes):
                                break
                            insn2 = struct.unpack_from("<I", tbytes, k + j * 4)[0]
                            if (insn2 & 0xFFC00000) == 0x91000000:
                                if ((insn2 >> 5) & 0x1F) == rd and ((insn2 >> 10) & 0xFFF) == target_off:
                                    fi = bisect.bisect_right(starts, pc) - 1
                                    if fi >= 0:
                                        return starts[fi] - text_vmaddr
        else:
            for k in range(0, len(tbytes) - 7):
                b0 = tbytes[k]
                if (b0 == 0x48 or b0 == 0x4C) and tbytes[k + 1] == 0x8D and (tbytes[k + 2] & 0xC7) == 0x05:
                    disp = struct.unpack_from("<i", tbytes, k + 3)[0]
                    if taddr + k + 7 + disp == str_va:
                        fi = bisect.bisect_right(starts, taddr + k) - 1
                        if fi >= 0:
                            return starts[fi] - text_vmaddr
    return None


def _read_key_args(frame, triple):
    if "arm64" in triple or "aarch64" in triple:
        ptr_reg = frame.FindRegister("x2")
        len_reg = frame.FindRegister("x3")
    else:
        ptr_reg = frame.FindRegister("rdx")
        len_reg = frame.FindRegister("rcx")
    if not ptr_reg or not len_reg:
        return 0, 0
    return ptr_reg.GetValueAsUnsigned(0), len_reg.GetValueAsUnsigned(0) & 0xFFFFFFFF


_STATE = {}


def on_key_hit(frame, bp_loc, *rest):
    """Synchronous breakpoint callback: capture key args and auto-continue (return False)."""
    st = _STATE
    if not st or not frame or not frame.IsValid():
        return False
    proc = frame.GetThread().GetProcess()
    if not proc or not proc.IsValid():
        return False
    pkey, nkey = _read_key_args(frame, st.get("triple", ""))
    if pkey == 0 or nkey == 0 or nkey > 128:
        return False
    rerr = lldb.SBError()
    raw = proc.ReadMemory(pkey, nkey, rerr)
    if not rerr.Success() or not raw:
        return False
    try:
        val = raw.decode("ascii")
        if not all(0x20 <= ord(c) <= 0x7E for c in val):
            val = raw.hex()
    except UnicodeDecodeError:
        val = raw.hex()
    if val and val not in st["seen"]:
        st["seen"].add(val)
        st["keys"].append(val)
        _atomic_write_keys(st["out_path"], st["keys"])
        print(f"[+] captured candidate key #{len(st['keys'])} (len={len(raw)})", flush=True)
    return False


def run_capture(debugger, command, result, internal_dict):
    cfg_path = os.environ.get("CHATVAULT_QQ_CONFIG", "")
    if not cfg_path or not os.path.exists(cfg_path):
        print("ERROR: CHATVAULT_QQ_CONFIG missing", flush=True)
        return
    with open(cfg_path, "r", encoding="utf-8") as f:
        cfg = json.load(f)

    out_path = cfg["out_path"]
    wait_sec = int(cfg.get("wait_sec", 180))
    mode = cfg.get("mode", "launch")
    exe_path = cfg.get("exe_path", "")
    attach_pid = int(cfg.get("pid", 0))
    offsets = cfg.get("offsets", {})
    default_offset = int(cfg.get("default_offset", 0))

    stop_requested = {"flag": False}

    def _on_sig(signum, frame):
        stop_requested["flag"] = True

    signal.signal(signal.SIGINT, _on_sig)
    signal.signal(signal.SIGTERM, _on_sig)

    debugger.SetAsync(True)
    # Use a dedicated SBListener so LLDB's own CLI driver cannot steal
    # eBroadcastBitStateChanged events and leave the target frozen on a stop.
    listener = lldb.SBListener("chatvault_qq")
    error = lldb.SBError()

    if mode == "attach":
        target = debugger.CreateTarget("")
        attach_info = lldb.SBAttachInfo(attach_pid)
        attach_info.SetListener(listener)
        process = target.Attach(attach_info, error)
        if not error.Success() or not process.IsValid():
            print(f"ERROR: attach to PID {attach_pid} failed: {error.GetCString()}", flush=True)
            return
        print(f"[+] attached to QQ (PID {process.GetProcessID()})", flush=True)
    else:
        target = debugger.CreateTarget(exe_path)
        if not target.IsValid():
            print(f"ERROR: could not create LLDB target for {exe_path}", flush=True)
            return
        args = []
        user_data_dir = cfg.get("user_data_dir", "")
        if user_data_dir:
            os.makedirs(user_data_dir, exist_ok=True)
            args.append(f"--user-data-dir={user_data_dir}")
        launch_info = lldb.SBLaunchInfo(args)
        launch_info.SetLaunchFlags(lldb.eLaunchFlagNone)
        launch_info.SetListener(listener)
        # Silence Electron/Chromium's noisy console logs so the user only sees
        # chatvault's own status messages.
        launch_info.AddOpenFileAction(1, os.devnull, False, True)
        launch_info.AddOpenFileAction(2, os.devnull, False, True)
        process = target.Launch(launch_info, error)
        if not error.Success() or not process.IsValid():
            print(f"ERROR: launch QQ failed: {error.GetCString()}", flush=True)
            return
        print(f"[+] launched isolated QQ copy (PID {process.GetProcessID()})", flush=True)

    target.GetBroadcaster().AddListener(listener, lldb.SBTarget.eBroadcastBitModulesLoaded)
    process.GetBroadcaster().AddListener(listener, lldb.SBProcess.eBroadcastBitStateChanged)

    triple = target.GetTriple() or ""
    hooked_modules = set()
    key_bp_ids = set()
    key_bp_addrs = set()
    seen_keys = set()
    captured_keys = []
    _STATE.clear()
    _STATE.update({
        "triple": triple,
        "out_path": out_path,
        "seen": seen_keys,
        "keys": captured_keys,
    })

    def try_hook_module(mod):
        if not mod or not mod.IsValid():
            return
        fs = mod.GetFileSpec()
        if not fs or fs.GetFilename() != "wrapper.node":
            return
        full_path = fs.fullpath or ""
        real_path = os.path.realpath(full_path) if full_path else ""
        if real_path in hooked_modules:
            return
        hdr = mod.GetObjectFileHeaderAddress()
        load_addr = hdr.GetLoadAddress(target) if hdr.IsValid() else lldb.LLDB_INVALID_ADDRESS
        if load_addr == lldb.LLDB_INVALID_ADDRESS:
            return
        off = offsets.get(real_path) or offsets.get(full_path)
        if not off and real_path and os.path.exists(real_path):
            off = _find_offset_fallback(real_path, triple)
        if not off:
            off = default_offset
        if not off:
            print(f"[!] wrapper.node loaded at {full_path} but nt_sqlite3_key_v2 offset unknown", flush=True)
            return
        bp_addr = load_addr + int(off)
        bp = target.BreakpointCreateByAddress(bp_addr)
        if bp.IsValid() and bp.GetNumLocations() > 0:
            hooked_modules.add(real_path)
            key_bp_ids.add(bp.GetID())
            key_bp_addrs.add(bp_addr)
            print(f"[+] armed nt_sqlite3_key_v2 breakpoint in wrapper.node", flush=True)

    def scan_modules():
        for i in range(target.GetNumModules()):
            try_hook_module(target.GetModuleAtIndex(i))

    fatal_repeats = {"pc": 0, "count": 0}

    def handle_stop(proc):
        """Process a stopped event; returns False if the target hit a fatal crash."""
        hit_bp = False
        fatal_pc = 0
        for i in range(proc.GetNumThreads()):
            th = proc.GetThreadAtIndex(i)
            reason = th.GetStopReason()
            frame = th.GetFrameAtIndex(0) if th.GetNumFrames() > 0 else None
            pc = frame.GetPC() if (frame and frame.IsValid()) else 0
            if reason == lldb.eStopReasonBreakpoint:
                bp_id = th.GetStopReasonDataAtIndex(0)
                if bp_id in key_bp_ids or pc in key_bp_addrs:
                    hit_bp = True
                    if frame and frame.IsValid():
                        on_key_hit(frame, None)
            elif reason == lldb.eStopReasonException:
                if pc in key_bp_addrs:
                    hit_bp = True
                    if frame and frame.IsValid():
                        on_key_hit(frame, None)
                elif pc != 0:
                    fatal_pc = pc
        if hit_bp:
            fatal_repeats["pc"] = 0
            fatal_repeats["count"] = 0
            return True
        if fatal_pc != 0:
            if fatal_pc == fatal_repeats["pc"]:
                fatal_repeats["count"] += 1
            else:
                fatal_repeats["pc"] = fatal_pc
                fatal_repeats["count"] = 1
            if fatal_repeats["count"] >= 3:
                return False
        return True

    scan_modules()
    if process.GetState() == lldb.eStateStopped:
        process.Continue()

    deadline = time.monotonic() + wait_sec
    event = lldb.SBEvent()
    while time.monotonic() < deadline and not stop_requested["flag"]:
        state = process.GetState()
        if state in (lldb.eStateExited, lldb.eStateCrashed, lldb.eStateDetached):
            break
        if not listener.WaitForEvent(1, event):
            if not hooked_modules:
                scan_modules()
            if process.GetState() == lldb.eStateStopped:
                scan_modules()
                if not handle_stop(process):
                    break
                if not stop_requested["flag"]:
                    process.Continue()
            continue
        if lldb.SBTarget.EventIsTargetEvent(event):
            n = lldb.SBTarget.GetNumModulesFromEvent(event)
            found_wrapper = False
            for i in range(n):
                m = lldb.SBTarget.GetModuleAtIndexFromEvent(i, event)
                if m.IsValid() and m.GetFileSpec().GetFilename() == "wrapper.node":
                    found_wrapper = True
            if found_wrapper:
                was_running = process.GetState() == lldb.eStateRunning
                if was_running:
                    process.Stop()
                scan_modules()
                if was_running and process.GetState() == lldb.eStateStopped:
                    process.Continue()
        elif lldb.SBProcess.EventIsProcessEvent(event):
            st = lldb.SBProcess.GetStateFromEvent(event)
            if st == lldb.eStateStopped:
                scan_modules()
                if not handle_stop(process):
                    break
                if not stop_requested["flag"]:
                    process.Continue()
            elif st in (lldb.eStateExited, lldb.eStateCrashed, lldb.eStateDetached):
                break

    # Clean shutdown: kill the temporary launched copy, or detach cleanly when attached.
    if process.IsValid():
        st = process.GetState()
        if st not in (lldb.eStateExited, lldb.eStateDetached):
            if mode == "attach":
                process.Detach()
            else:
                process.Kill()

    if captured_keys:
        _atomic_write_keys(out_path, captured_keys)


def __lldb_init_module(debugger, internal_dict):
    debugger.HandleCommand("command script add -f lldb_capture.run_capture chatvault_qq_capture")
