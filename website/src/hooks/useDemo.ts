"use client";

import { useEffect, useRef, useState } from "react";
import { useMotion } from "@/components/Motion";

// Start once enough of the scene is visible. Reset only on a full exit.
export function useDemo<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const { paused } = useMotion();
  const [visible, setVisible] = useState(false);
  useEffect(() => {
    const element = ref.current;
    if (!element) return;
    const observer = new IntersectionObserver(
      ([entry]) => {
        if (!entry.isIntersecting) setVisible(false);
        else if (entry.intersectionRatio >= 0.3) setVisible(true);
      },
      { threshold: [0, 0.3] },
    );
    function observe() {
      observer.disconnect();
      if (document.hidden) setVisible(false);
      else observer.observe(element!);
    }
    observe();
    document.addEventListener("visibilitychange", observe);
    return () => {
      observer.disconnect();
      document.removeEventListener("visibilitychange", observe);
    };
  }, []);
  return { ref, active: visible && !paused, paused };
}

// Each entry is an absolute offset in milliseconds from the start of the demo.
export function useSequence<T extends HTMLElement>(offsets: readonly number[]) {
  const { ref, active, paused } = useDemo<T>();
  const [step, setStep] = useState(0);
  useEffect(() => {
    if (!active) return;
    const timers = offsets.map((time, i) =>
      window.setTimeout(() => setStep(i + 1), time),
    );
    return () => {
      timers.forEach((id) => window.clearTimeout(id));
      setStep(0);
    };
  }, [active, offsets]);
  return { ref, step: paused ? offsets.length : step };
}
