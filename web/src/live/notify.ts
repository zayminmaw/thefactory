import type { Card } from "../api/types";

// Browser notifications are opt-in: the user turns them on in the header.
const KEY = "tf.notify";

export function notificationsEnabled(): boolean {
  return (
    typeof Notification !== "undefined" &&
    Notification.permission === "granted" &&
    localStorage.getItem(KEY) === "on"
  );
}

export async function setNotifications(on: boolean): Promise<boolean> {
  if (!on) {
    localStorage.setItem(KEY, "off");
    return false;
  }
  if (typeof Notification === "undefined") return false;
  const perm = Notification.permission === "granted" ? "granted" : await Notification.requestPermission();
  const ok = perm === "granted";
  localStorage.setItem(KEY, ok ? "on" : "off");
  return ok;
}

export function notifyNeedsYou(card: Card) {
  if (!notificationsEnabled()) return;
  const n = new Notification(`${card.key} needs you`, { body: card.title, tag: `card-${card.id}` });
  n.onclick = () => {
    window.focus();
    window.location.assign(`/p/${card.project_id}/inbox`);
  };
}
