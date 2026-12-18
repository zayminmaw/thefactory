import { useEffect, useLayoutEffect, useRef } from "react";
import { useParams, useSearchParams } from "react-router";
import { useProjects } from "./api/queries";

export function useProjectId(): number | undefined {
  const { projectId } = useParams();
  const n = Number(projectId);
  return Number.isFinite(n) && n > 0 ? n : undefined;
}

export function useProject() {
  const id = useProjectId();
  const projects = useProjects();
  return projects.data?.find((p) => p.id === id);
}

/** The page's tab, kept in the URL as ?tab= (absent for the first, default tab). */
export function useTabParam<T extends string>(ids: readonly T[]): [T, (t: T) => void] {
  const [params, setParams] = useSearchParams();
  const tab = ids.find((t) => t === params.get("tab")) ?? ids[0];
  const setTab = (t: T) => setParams(t === ids[0] ? {} : { tab: t }, { replace: true });
  return [tab, setTab];
}

function typingIn(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null;
  if (!el) return false;
  const tag = el.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || el.isContentEditable || !!el.closest?.(".xterm");
}

/** Single-key shortcuts (no modifiers), ignored while typing or when a dialog is open. */
export function useHotkeys(map: Record<string, () => void>, enabled = true) {
  const ref = useRef(map);
  useLayoutEffect(() => {
    ref.current = map;
  });
  useEffect(() => {
    if (!enabled) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || typingIn(e.target)) return;
      if (document.querySelector(".modal-backdrop")) return;
      const fn = ref.current[e.key];
      if (fn) {
        e.preventDefault();
        fn();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [enabled]);
}
