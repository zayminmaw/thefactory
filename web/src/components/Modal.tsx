import { useEffect, type ReactNode } from "react";
import { IconX } from "./icons";
import { cx, IconButton } from "./ui";

export function Modal({
  title,
  description,
  onClose,
  children,
  wide,
}: {
  title: string;
  description?: ReactNode;
  onClose: () => void;
  children: ReactNode;
  wide?: boolean;
}) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);
  return (
    // .modal-backdrop is how hotkeys and the drawer know a dialog is open.
    <div
      className="modal-backdrop fixed inset-0 z-50 flex items-start justify-center overflow-y-auto bg-black/35 px-4 py-[8vh] backdrop-blur-[2px]"
      onMouseDown={(e) => e.target === e.currentTarget && onClose()}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={title}
        className={cx("w-full rounded-2xl border border-line bg-raised shadow-pop animate-in", wide ? "max-w-2xl" : "max-w-lg")}
      >
        <div className="flex items-start gap-3 px-6 pt-5 pb-1">
          <div className="flex-1">
            <h2 className="text-base font-semibold">{title}</h2>
            {description && <p className="mt-1 text-[13px] text-ink-muted">{description}</p>}
          </div>
          <IconButton label="Close" onClick={onClose} className="-mr-2">
            <IconX />
          </IconButton>
        </div>
        <div className="px-6 pt-3 pb-6">{children}</div>
      </div>
    </div>
  );
}
