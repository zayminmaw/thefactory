import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";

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
      <div className="toasts" role="status" aria-live="polite">
        {items.map((t) => (
          <div key={t.id} className={`toast toast-${t.kind}`} onClick={() => setItems((l) => l.filter((x) => x.id !== t.id))}>
            {t.text}
          </div>
        ))}
      </div>
    </Ctx.Provider>
  );
}
