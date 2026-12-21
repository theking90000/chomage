"use client";
import {
  createContext,
  useContext,
  useEffect,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react";

type Motion = { paused: boolean; toggle: () => void };
const MotionContext = createContext<Motion | null>(null);
const query = "(prefers-reduced-motion: reduce)";

function subscribe(onChange: () => void) {
  const media = window.matchMedia(query);
  media.addEventListener("change", onChange);
  return () => media.removeEventListener("change", onChange);
}

export function MotionProvider({ children }: { children: ReactNode }) {
  const prefersReduced = useSyncExternalStore(
    subscribe,
    () => window.matchMedia(query).matches,
    () => true,
  );
  const [override, setOverride] = useState<boolean>();
  const paused = override ?? prefersReduced;
  useEffect(() => {
    const root = document.documentElement;
    root.classList.toggle("paused", paused);
    root.classList.toggle("motion-enabled", !paused);
    return () => root.classList.remove("paused", "motion-enabled");
  }, [paused]);

  return (
    <MotionContext.Provider
      value={{ paused, toggle: () => setOverride(!paused) }}
    >
      {children}
    </MotionContext.Provider>
  );
}

export function useMotion() {
  const motion = useContext(MotionContext);
  if (!motion) throw new Error("Missing MotionProvider");
  return motion;
}
