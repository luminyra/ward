import { useId } from "react";

import { Checkbox } from "@/components/ui/checkbox";

// CheckList picks any of a few options, each with a line of its own.
export function CheckList({ items, value, onChange }: { items: { value: string; label: string; hint?: string }[]; value: string[]; onChange: (value: string[]) => void }) {
  const id = useId();
  return (
    <div className="flex flex-col gap-2">
      {items.map((o) => (
        <label key={o.value} htmlFor={`${id}-${o.value}`} className="flex cursor-pointer items-start gap-3 rounded-xl border p-3 transition-colors hover:border-input has-data-checked:border-primary/40 has-data-checked:bg-brand-wash">
          <Checkbox id={`${id}-${o.value}`} className="mt-0.5" checked={value.includes(o.value)} onCheckedChange={(on) => onChange(items.map((x) => x.value).filter((v) => (v === o.value ? on : value.includes(v))))} />
          <span className="flex flex-col text-sm">
            <span className="font-medium">{o.label}</span>
            {o.hint && <span className="text-xs text-muted-foreground">{o.hint}</span>}
          </span>
        </label>
      ))}
    </div>
  );
}
