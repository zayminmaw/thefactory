import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";
import type { FriendlyError } from "../lib/errors";
import { IconAlert, IconCheck } from "./icons";
import { cx, RawError } from "./ui";

type Kind = "error" | "info" | "ok";
/** A plain line, or an error from describeError (title, hint, raw). */
type Body = string | FriendlyError;
interface ToastItem {
  id: number;
  body: Body;
  kind: Kind;
}

const Ctx = createContext<(body: Body, kind?: Kind) => void>(() => {});

export function useToast() {
  return useContext(Ctx);
}

let next = 1;

// Module-level emitter so code outside React (the QueryClient's MutationCache) can toast.
let emit: ((body: Body, kind?: Kind) => void) | null = null;

/** Shows a toast from outside the component tree. A no-op until ToastProvider mounts. */
export function showToast(body: Body, kind?: Kind) {
  emit?.(body, kind);
}

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([]);
  const push = useCallback((body: Body, kind: Kind = "info") => {
    const id = next++;
    setItems((l) => [...l.slice(-3), { id, body, kind }]);
    const long = typeof body !== "string" && (body.raw || body.hint);
    setTimeout(() => setItems((l) => l.filter((t) => t.id !== id)), kind === "error" ? (long ? 12000 : 7000) : 3500);
  }, []);
  useEffect(() => {
    emit = push;
    return () => {
      if (emit === push) emit = null;
    };
  }, [push]);
  return (
    <Ctx.Provider value={push}>
      {children}
      <div className="pointer-events-none fixed right-5 bottom-5 z-[60] flex w-[22rem] flex-col gap-2" role="status" aria-live="polite">
        {items.map((t) => (
          <div
            key={t.id}
            onClick={() => setItems((l) => l.filter((x) => x.id !== t.id))}
            className={cx(
              "pointer-events-auto flex cursor-pointer items-start gap-2.5 rounded-lg border bg-raised px-3.5 py-2.5 text-[13px] text-ink shadow-pop animate-in",
              t.kind === "error" ? "border-err/30" : "border-line",
            )}
          >
            <span className={cx("mt-0.5 shrink-0", t.kind === "error" ? "text-err" : t.kind === "ok" ? "text-ok" : "text-info")}>
              {t.kind === "error" ? <IconAlert /> : <IconCheck />}
            </span>
            {typeof t.body === "string" ? (
              <span className="min-w-0 break-words">{t.body}</span>
            ) : (
              <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="font-medium break-words">{t.body.title}</span>
                {t.body.hint && <span className="text-ink-muted">{t.body.hint}</span>}
                {t.body.raw && <RawError text={t.body.raw} className="mt-1 cursor-text select-text" />}
              </span>
            )}
          </div>
        ))}
      </div>
    </Ctx.Provider>
  );
}
