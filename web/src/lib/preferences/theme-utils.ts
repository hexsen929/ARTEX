import type { ResolvedThemeMode, ThemeMode } from "./theme";

export function resolveThemeMode(mode: ThemeMode): ResolvedThemeMode {
  if (mode === "system") {
    const prefersDark = window.matchMedia?.("(prefers-color-scheme: dark)")?.matches;
    return prefersDark ? "dark" : "light";
  }
  return mode === "dark" ? "dark" : "light";
}

let transitionTimer: ReturnType<typeof setTimeout> | undefined;
function beginThemeTransition() {
 if (window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
 const doc=document.documentElement;
 if (transitionTimer) clearTimeout(transitionTimer);
 doc.classList.add("theme-transition");
 transitionTimer=setTimeout(()=>doc.classList.remove("theme-transition"),300);
}

export function applyThemeMode(mode: ThemeMode): ResolvedThemeMode {
  const resolved = resolveThemeMode(mode);
  const doc = document.documentElement;
  doc.setAttribute("data-theme-mode", mode);
  if(doc.getAttribute("data-theme-ready")) beginThemeTransition();
  doc.setAttribute("data-theme-ready","true");
  doc.classList.toggle("dark", resolved === "dark");
  doc.style.colorScheme = resolved;

  return resolved;
}

export function applyThemePreset(value: string) {
  beginThemeTransition();
  document.documentElement.setAttribute("data-theme-preset", value);
}

export function subscribeToSystemTheme(onChange: (mode: ResolvedThemeMode) => void): () => void {
  if (typeof window === "undefined") return () => undefined;
  const media = window.matchMedia?.("(prefers-color-scheme: dark)");
  if (!media) return () => undefined;

  const listener = (event: MediaQueryListEvent) => {
    onChange(event.matches ? "dark" : "light");
  };

  media.addEventListener("change", listener);

  return () => {
    media.removeEventListener("change", listener);
  };
}
