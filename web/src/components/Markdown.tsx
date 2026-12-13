import { memo } from "react";
import ReactMarkdown from "react-markdown";

/** Renders agent-written markdown. Raw HTML in the source is not rendered. */
export const Markdown = memo(function Markdown({ source }: { source: string }) {
  return (
    <div className="markdown">
      <ReactMarkdown>{source}</ReactMarkdown>
    </div>
  );
});
