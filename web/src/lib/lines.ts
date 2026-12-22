// Lists of URLs and origins are edited as text, one to a line.
export function lines(text: string): string[] {
  return [...new Set(text.split(/\s+/).filter(Boolean))];
}

// splitList reads a comma- or space-separated list.
export function splitList(text: string): string[] {
  return text.split(/[,\s]+/).filter(Boolean);
}

export const joinList = (list: string[] | undefined) => (list ?? []).join(", ");
