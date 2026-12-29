export function find(selector: string): HTMLElement {
  const element = document.querySelector<HTMLElement>(selector);
  if (!element) throw new Error(`the page has no ${selector}`);
  return element;
}

export const all = (selector: string) => document.querySelectorAll<HTMLElement>(selector);
