import { useEffect, useRef } from "react";

import { getAccessWheelDeltaPx, isAccessScrolledToEnd } from "@/pages/access/utils";

export const useAccessScrollTakeover = () => {
  const scrollRef = useRef<HTMLDivElement>(null);
  const takeoverRef = useRef<HTMLElement>(null);

  useEffect(() => {
    const scroll = scrollRef.current;
    if (scroll === null) return;

    const handleWheel = (event: WheelEvent) => {
      const takeover = takeoverRef.current;
      if (event.deltaY <= 0 || event.ctrlKey || takeover === null) return;
      if (!(event.target instanceof Node) || !takeover.contains(event.target)) return;
      if (isAccessScrolledToEnd(scroll)) return;
      event.preventDefault();
      scroll.scrollBy({ top: getAccessWheelDeltaPx(event, scroll.clientHeight) });
    };

    scroll.addEventListener("wheel", handleWheel, { passive: false });
    return () => scroll.removeEventListener("wheel", handleWheel);
  }, []);

  return { scrollRef, takeoverRef };
};
