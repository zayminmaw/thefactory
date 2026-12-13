import { memo } from "react";
import ReactMarkdown from "react-markdown";

/**
 * Renders agent-written markdown. Raw HTML in the source is not rendered.
 * onAccent: the text sits on an accent background (the user's own chat
 * bubble), so headings, links, code and rules take the bubble's text color.
 */
export const Markdown = memo(function Markdown({ source, onAccent }: { source: string; onAccent?: boolean }) {
  return (
    <div className={onAccent ? "markdown markdown-on-accent" : "markdown"}>
      <ReactMarkdown>{source}</ReactMarkdown>
    </div>
  );
});
