import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";
import { IconAlert, IconCheck } from "./icons";
import { cx } from "./ui";

type Kind = "error" | "info" | "ok";
interface ToastItem {
  id: number;
  text: string;
  kind: Kind;
}

const Ctx = createContext<(text: string, kind?: Kind) => void>(() => {});

export function useToast() {
  return useContext(Ctx);
}

let next = 1;

// Module-level emitter so code outside React (the QueryClient's MutationCache) can toast.
let emit: ((text: string, kind?: Kind) => void) | null = null;

/** Shows a toast from outside the component tree. A no-op until ToastProvider mounts. */
export function showToast(text: string, kind?: Kind) {
  emit?.(text, kind);
}

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([]);
  const push = useCallback((text: string, kind: Kind = "info") => {
    const id = next++;
    setItems((l) => [...l.slice(-3), { id, text, kind }]);
    setTimeout(() => setItems((l) => l.filter((t) => t.id !== id)), kind === "error" ? 7000 : 3500);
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
            <span className="min-w-0 break-words">{t.text}</span>
          </div>
        ))}
      </div>
    </Ctx.Provider>
  );
}
