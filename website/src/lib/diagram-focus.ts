/** Only make a diagram group a tab stop once it can highlight its connections. */
export function diagramFocus(highlight: (active: boolean) => void) {
  return (group: SVGGElement) => {
    group.tabIndex = 0;
    const update = () => highlight(group.matches(":hover, :focus"));
    const events = ["mouseenter", "mouseleave", "focus", "blur"];
    for (const event of events) group.addEventListener(event, update);
    return () => {
      for (const event of events) group.removeEventListener(event, update);
      group.removeAttribute("tabindex");
    };
  };
}
