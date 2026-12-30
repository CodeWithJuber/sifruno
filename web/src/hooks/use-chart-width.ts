import { useLayoutEffect, useRef, useState } from "react";
import type { RefObject } from "react";

// The width a chart has on the page, so it is drawn at that size: it fills its
// card, and its words stay as large as the page's own on any screen.
export function useChartWidth(): [RefObject<HTMLDivElement | null>, number] {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(660);
  useLayoutEffect(() => {
    const element = box.current;
    if (!element) return;
    const measure = () => {
      const { paddingLeft, paddingRight } = getComputedStyle(element);
      setWidth(Math.max(240, Math.round(element.clientWidth - parseFloat(paddingLeft) - parseFloat(paddingRight))));
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  return [box, width];
}
