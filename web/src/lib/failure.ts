// ward answers errors as problem details ({title, status, detail}), in the
// language it is asked in. saidBy is what it says is wrong, or undefined when
// the answer is not ward's: a proxy's page, or none.
export function saidBy(text: string): string | undefined {
  try {
    const v = JSON.parse(text);
    return v?.detail || v?.title || v?.message ? String(v.detail || v.title || v.message) : undefined;
  } catch {
    return undefined;
  }
}

// failureOf is what the console says itself of an answer that is not
// ward's. Status 0 is no answer at all.
export function failureOf(status: number): "network" | "server" | "refused" {
  return status === 0 ? "network" : status >= 500 ? "server" : "refused";
}
