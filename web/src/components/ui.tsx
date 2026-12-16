import { useEffect, useRef, useState, type ButtonHTMLAttributes, type ReactNode } from "react";
import { describeError, type FriendlyError } from "../lib/errors";
import { IconAlert, IconChevronDown, IconChevronRight } from "./icons";

/** Joins class names, skipping falsy ones. */
export function cx(...parts: (string | false | null | undefined)[]): string {
  return parts.filter(Boolean).join(" ");
}

type Variant = "primary" | "secondary" | "ghost" | "danger-ghost" | "danger";
type Size = "xs" | "sm" | "md";

const VARIANT: Record<Variant, string> = {
  primary: "bg-accent text-accent-ink shadow-card hover:bg-accent-hover border border-transparent",
  secondary: "bg-surface text-ink border border-line shadow-card hover:bg-subtle hover:border-line-strong",
  ghost: "text-ink-muted hover:text-ink hover:bg-subtle border border-transparent",
  "danger-ghost": "text-err hover:bg-err-soft border border-transparent",
  danger: "bg-err text-white shadow-card hover:bg-err/90 border border-transparent",
};
const SIZE: Record<Size, string> = {
  xs: "h-6 px-1.5 text-xs gap-1 rounded",
  sm: "h-7 px-2.5 text-[13px] gap-1.5 rounded-md",
  md: "h-8.5 px-3.5 text-sm gap-2 rounded-md",
};

export function buttonClass(variant: Variant = "secondary", size: Size = "sm", extra?: string) {
  return cx(
    "inline-flex shrink-0 items-center justify-center font-medium whitespace-nowrap transition-colors select-none cursor-pointer",
    "disabled:pointer-events-none disabled:opacity-50",
    VARIANT[variant],
    SIZE[size],
    extra,
  );
}

export function Button({
  variant = "secondary",
  size = "sm",
  className,
  type = "button",
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant; size?: Size }) {
  return <button type={type} className={buttonClass(variant, size, className)} {...rest} />;
}

export function IconButton({
  label,
  className,
  children,
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & { label: string }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      className={cx(
        "inline-flex shrink-0 cursor-pointer items-center justify-center rounded-md text-ink-muted transition-colors hover:bg-subtle hover:text-ink disabled:opacity-50",
        // A caller's size-* must win, but .size-7 comes later in the CSS than
        // smaller sizes, so the default applies only when none is given.
        !/(^|\s)size-/.test(className ?? "") && "size-7",
        className,
      )}
      {...rest}
    >
      {children}
    </button>
  );
}

export type Tone = "neutral" | "accent" | "ok" | "warn" | "err" | "info";
const TONE: Record<Tone, string> = {
  neutral: "bg-subtle text-ink-muted border-line",
  accent: "bg-accent-soft text-accent border-accent-line",
  ok: "bg-ok-soft text-ok border-ok/20",
  warn: "bg-warn-soft text-warn border-warn/20",
  err: "bg-err-soft text-err border-err/20",
  info: "bg-info-soft text-info border-info/20",
};

export function Badge({ tone = "neutral", children, className, title }: { tone?: Tone; children: ReactNode; className?: string; title?: string }) {
  return (
    <span
      title={title}
      className={cx("inline-flex h-5 items-center gap-1 rounded-full border px-2 text-[11px] font-medium whitespace-nowrap", TONE[tone], className)}
    >
      {children}
    </span>
  );
}

/** Section heading inside panels and drawers. */
export function SectionLabel({ children, className }: { children: ReactNode; className?: string }) {
  return <h3 className={cx("text-xs font-semibold tracking-wide text-ink-faint uppercase", className)}>{children}</h3>;
}

/** Fold indicator for collapsible rows. */
export function Chevron({ open, className }: { open: boolean; className?: string }) {
  const Icon = open ? IconChevronDown : IconChevronRight;
  return <Icon size={12} className={cx("shrink-0 text-ink-faint", className)} />;
}

export function Loading({ what }: { what?: string }) {
  return <p className="flex items-center gap-2 p-1 text-[13px] text-ink-faint">Loading{what ? ` ${what}` : ""}…</p>;
}

/** The raw error text, small and monospace, under a friendly message. Long text scrolls. */
export function RawError({ text, className }: { text: string; className?: string }) {
  return (
    <pre
      className={cx("max-h-28 overflow-auto font-mono text-[11px] leading-relaxed break-words whitespace-pre-wrap text-ink-faint", className)}
      onClick={(e) => e.stopPropagation()}
    >
      {text}
    </pre>
  );
}

/** An error for people: a plain sentence, the next step when there is one, and the raw message underneath. */
export function ErrorText({ error, friendly, className }: { error?: unknown; friendly?: FriendlyError; className?: string }) {
  const f = friendly ?? describeError(error);
  return (
    <div className={cx("flex min-w-0 flex-col gap-0.5 text-[13px]", className)}>
      <span className="font-medium text-err">{f.title}</span>
      {f.hint && <span className="text-ink-muted">{f.hint}</span>}
      {f.raw && <RawError text={f.raw} className="mt-1" />}
    </div>
  );
}

export function ErrorNote({ error }: { error: unknown }) {
  return (
    <div role="alert" className="flex gap-2.5 rounded-lg border border-err/20 bg-err-soft px-3.5 py-2.5">
      <IconAlert className="mt-0.5 shrink-0 text-err" />
      <ErrorText error={error} />
    </div>
  );
}

/** Inline placeholder for an empty list or panel. */
export function EmptyNote({ children }: { children: ReactNode }) {
  return <p className="rounded-lg border border-dashed border-line px-4 py-6 text-center text-[13px] text-ink-faint">{children}</p>;
}

export function Field({ label, hint, children, className }: { label: ReactNode; hint?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <label className={cx("flex flex-col gap-1.5", className)}>
      <span className="text-xs font-medium text-ink-muted">{label}</span>
      {children}
      {hint && <span className="text-xs text-ink-faint">{hint}</span>}
    </label>
  );
}

/** A bordered surface with an optional title row. */
export function Panel({
  title,
  description,
  actions,
  children,
  className,
  bodyClassName,
}: {
  title?: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  children?: ReactNode;
  className?: string;
  bodyClassName?: string;
}) {
  return (
    <section className={cx("rounded-xl border border-line bg-surface shadow-card", className)}>
      {(title || actions) && (
        <header className="flex items-start gap-3 border-b border-line px-4 py-3">
          <div className="min-w-0 flex-1">
            {title && <h3 className="text-sm font-semibold text-ink">{title}</h3>}
            {description && <p className="mt-0.5 text-xs text-ink-muted">{description}</p>}
          </div>
          {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
        </header>
      )}
      <div className={cx("p-4", bodyClassName)}>{children}</div>
    </section>
  );
}

/** Title row at the top of a page. */
export function PageHeader({
  title,
  description,
  actions,
  meta,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  meta?: ReactNode;
}) {
  return (
    <header className="flex flex-wrap items-start gap-x-4 gap-y-2">
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <h1 className="text-xl font-semibold tracking-tight text-ink">{title}</h1>
          {meta}
        </div>
        {description && <p className="mt-1 max-w-2xl text-[13px] text-ink-muted">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </header>
  );
}

/** A full page body with the standard width and padding. */
export function Page({ children, wide }: { children: ReactNode; wide?: boolean }) {
  return <div className={cx("mx-auto flex w-full flex-col gap-6 px-8 py-7", wide ? "max-w-[1400px]" : "max-w-6xl")}>{children}</div>;
}

export function EmptyState({ icon, title, children, action }: { icon?: ReactNode; title: ReactNode; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center px-6 py-16 text-center animate-in">
      {icon && <div className="mb-4 flex size-11 items-center justify-center rounded-xl border border-line bg-surface text-ink-muted shadow-card">{icon}</div>}
      <h2 className="text-base font-semibold text-ink">{title}</h2>
      {children && <div className="mt-1.5 max-w-md text-[13px] text-ink-muted">{children}</div>}
      {action && <div className="mt-5">{action}</div>}
    </div>
  );
}

export function Tabs<T extends string>({
  tabs,
  value,
  onChange,
  className,
}: {
  tabs: readonly { id: T; label: ReactNode }[];
  value: T;
  onChange: (t: T) => void;
  className?: string;
}) {
  return (
    <nav role="tablist" className={cx("flex gap-1 border-b border-line", className)}>
      {tabs.map((t) => (
        <button
          key={t.id}
          role="tab"
          type="button"
          aria-selected={value === t.id}
          onClick={() => onChange(t.id)}
          className={cx(
            "relative -mb-px flex h-9 cursor-pointer items-center gap-1.5 border-b-2 px-2.5 text-[13px] font-medium transition-colors",
            value === t.id ? "border-accent text-ink" : "border-transparent text-ink-muted hover:text-ink",
          )}
        >
          {t.label}
        </button>
      ))}
    </nav>
  );
}

export function Switch({
  checked,
  onChange,
  label,
  title,
  disabled,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  label?: ReactNode;
  title?: string;
  disabled?: boolean;
}) {
  return (
    <label className={cx("inline-flex items-center gap-2 select-none", disabled ? "cursor-not-allowed opacity-50" : "cursor-pointer")} title={title}>
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        disabled={disabled}
        onClick={() => onChange(!checked)}
        className={cx(
          "relative inline-flex h-4.5 w-8 shrink-0 items-center rounded-full border transition-colors",
          disabled ? "cursor-not-allowed" : "cursor-pointer",
          checked ? "border-accent bg-accent" : "border-line-strong bg-sunken",
        )}
      >
        <span
          className={cx(
            "inline-block size-3.5 rounded-full bg-white shadow transition-transform",
            checked ? "translate-x-[14px]" : "translate-x-px",
          )}
        />
      </button>
      {label && <span className="text-[13px] text-ink-muted">{label}</span>}
    </label>
  );
}

/** A section that folds; used for evidence and logs. */
export function Disclosure({ title, defaultOpen = false, children }: { title: ReactNode; defaultOpen?: boolean; children: ReactNode }) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <section className="rounded-xl border border-line bg-surface shadow-card">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="flex w-full cursor-pointer items-center gap-2 px-4 py-3 text-left text-sm font-semibold text-ink"
      >
        <Chevron open={open} className="size-4" />
        <span className="flex-1">{title}</span>
      </button>
      {open && <div className="border-t border-line p-4">{children}</div>}
    </section>
  );
}

/** A small popover menu anchored to a trigger. Closes on outside click and Escape. */
export function Menu({
  trigger,
  children,
  align = "left",
  className,
}: {
  trigger: (props: { open: boolean; toggle: () => void }) => ReactNode;
  children: (close: () => void) => ReactNode;
  /** "stretch" makes the menu exactly as wide as its trigger. */
  align?: "left" | "right" | "stretch";
  className?: string;
}) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => !ref.current?.contains(e.target as Node) && setOpen(false);
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);
  return (
    <div ref={ref} className={cx("relative", className)}>
      {trigger({ open, toggle: () => setOpen(!open) })}
      {open && (
        <div
          role="menu"
          className={cx(
            "absolute z-40 mt-1 min-w-52 overflow-hidden rounded-lg border border-line bg-raised p-1 shadow-pop animate-in",
            align === "right" ? "right-0" : align === "stretch" ? "inset-x-0" : "left-0",
          )}
        >
          {children(() => setOpen(false))}
        </div>
      )}
    </div>
  );
}

export function MenuItem({
  children,
  onClick,
  danger,
  disabled,
  hint,
}: {
  children: ReactNode;
  onClick: () => void;
  danger?: boolean;
  disabled?: boolean;
  hint?: ReactNode;
}) {
  return (
    <button
      type="button"
      role="menuitem"
      disabled={disabled}
      onClick={onClick}
      className={cx(
        "flex w-full cursor-pointer flex-col items-start gap-0.5 rounded-md px-2.5 py-1.5 text-left text-[13px] transition-colors disabled:cursor-not-allowed disabled:opacity-45",
        danger ? "text-err hover:bg-err-soft" : "text-ink hover:bg-subtle",
      )}
    >
      <span className="font-medium">{children}</span>
      {hint && <span className="text-xs text-ink-muted">{hint}</span>}
    </button>
  );
}

/** Definition list of facts, label on the left. */
export function Facts({ items, className }: { items: [ReactNode, ReactNode][]; className?: string }) {
  return (
    <dl className={cx("grid grid-cols-[minmax(7rem,max-content)_1fr] gap-x-6 gap-y-2 text-[13px]", className)}>
      {items.map(([k, v], i) => (
        <div key={i} className="contents">
          <dt className="text-ink-muted">{k}</dt>
          <dd className="min-w-0 break-words text-ink">{v}</dd>
        </div>
      ))}
    </dl>
  );
}

export function Callout({ tone = "info", icon, children, className }: { tone?: Tone; icon?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <div className={cx("flex gap-3 rounded-lg border px-3.5 py-3 text-[13px]", TONE[tone], className)}>
      {icon && <span className="mt-0.5 shrink-0">{icon}</span>}
      <div className="min-w-0 flex-1 text-ink">{children}</div>
    </div>
  );
}
