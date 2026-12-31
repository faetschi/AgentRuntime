import type * as React from "react";
import { cn } from "../../lib/cn";

export function Card({ className, ...props }: React.ComponentProps<"section">) {
	return <section data-slot="card" className={cn("rounded-2xl bg-card p-4 pb-6 sm:p-7", className)} {...props} />;
}

export function CardHeader({ className, ...props }: React.ComponentProps<"div">) {
	return <div data-slot="card-header" className={cn("mb-4 flex min-h-8 items-center gap-2", className)} {...props} />;
}

export function CardTitle({ className, ...props }: React.ComponentProps<"h2">) {
	return <h2 data-slot="card-title" className={cn("font-heading font-semibold text-[1.1875rem]", className)} {...props} />;
}
