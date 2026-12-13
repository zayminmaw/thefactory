import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { MutationCache, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "react-router/dom";
import { router } from "./App";
import { describeError } from "./lib/errors";
import { showToast, ToastProvider } from "./components/Toast";
import "./styles.css";

const queryClient = new QueryClient({
  // Every failed mutation toasts its error, unless it opts out with meta.toastError: false
  // (e.g. dialogs that show the error inline).
  mutationCache: new MutationCache({
    onError: (e, _vars, _ctx, mutation) => {
      if (mutation.meta?.toastError === false) return;
      showToast(describeError(e), "error");
    },
  }),
  defaultOptions: {
    queries: {
      // Live updates come from the SSE stream; nothing polls or refetches on focus.
      staleTime: Infinity,
      refetchOnWindowFocus: false,
      retry: 1,
    },
  },
});

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    </QueryClientProvider>
  </StrictMode>,
);
