import { Badge } from "@/components/ui/badge";

// Tags shows roles, scopes or event types; none is a dash or what it means.
export function Tags({ items, none = "—" }: { items?: string[]; none?: string }) {
  if (!items?.length) return <span className="text-muted-foreground">{none}</span>;
  return (
    <span className="inline-flex flex-wrap gap-1.5">
      {items.map((x) => (
        <Badge key={x} variant="secondary" className="font-mono text-xs">
          {x}
        </Badge>
      ))}
    </span>
  );
}
