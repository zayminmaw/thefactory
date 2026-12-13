import { useEffect, useRef, useState } from "react";
import { Terminal as XTerm } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";

import type { Backend } from "../api/types";

/** The sign-in terminal's ?cmd= value, from Backend.sign_in.key. */
export type TerminalCmd = NonNullable<Backend["sign_in"]>["key"];

/**
 * Sign-in terminal: xterm.js over the /api/terminal WebSocket. Binary frames
 * carry PTY bytes both ways; resize is a JSON text frame. Nothing typed or
 * shown here is stored by the board.
 */
export function SignInTerminal({ cmd, onExit }: { cmd: TerminalCmd; onExit?: () => void }) {
  const host = useRef<HTMLDivElement>(null);
  const [state, setState] = useState<"connecting" | "open" | "closed">("connecting");

  useEffect(() => {
    const el = host.current;
    if (!el) return;
    const term = new XTerm({ cursorBlink: true, fontSize: 13, convertEol: false, scrollback: 2000 });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(el);

    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(`${proto}//${location.host}/api/terminal?cmd=${encodeURIComponent(cmd)}`);
    ws.binaryType = "arraybuffer";
    const enc = new TextEncoder();

    const sendResize = () => {
      try {
        fit.fit();
      } catch {
        return;
      }
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
      }
    };

    let opened = false;
    ws.onopen = () => {
      opened = true;
      setState("open");
      sendResize();
      term.focus();
    };
    ws.onmessage = (m) => {
      if (m.data instanceof ArrayBuffer) term.write(new Uint8Array(m.data));
      else term.write(String(m.data));
    };
    ws.onclose = () => {
      setState("closed");
      term.write(opened ? "\r\n\x1b[2m[session ended]\x1b[0m\r\n" : "\x1b[31mCould not open the terminal. Run the command above in your own terminal instead.\x1b[0m\r\n");
      onExit?.();
    };
    const dataSub = term.onData((d) => ws.readyState === WebSocket.OPEN && ws.send(enc.encode(d)));
    const binSub = term.onBinary((d) => {
      if (ws.readyState !== WebSocket.OPEN) return;
      const buf = new Uint8Array(d.length);
      for (let i = 0; i < d.length; i++) buf[i] = d.charCodeAt(i) & 0xff;
      ws.send(buf);
    });
    const ro = new ResizeObserver(() => sendResize());
    ro.observe(el);

    return () => {
      ro.disconnect();
      dataSub.dispose();
      binSub.dispose();
      ws.onclose = null;
      ws.close();
      term.dispose();
    };
  }, [cmd]);

  return (
    <div className="overflow-hidden rounded-b-xl bg-[#0c0c0e]">
      <div className="flex items-center gap-2 border-b border-white/10 px-3 py-1.5 font-mono text-[11px] text-zinc-400">
        <span className={state === "open" ? "text-emerald-400" : state === "closed" ? "text-rose-400" : "text-amber-400"}>●</span>
        {cmd} · {state}
      </div>
      <div className="terminal h-[22rem]" ref={host} />
    </div>
  );
}
