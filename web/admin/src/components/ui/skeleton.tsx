import type * as React from "react";
import { cn } from "../../lib/cn";

export function Skeleton({ className, ...props }: React.ComponentProps<"div">) {
	return <div data-slot="skeleton" aria-hidden className={cn("animate-pulse rounded-md bg-track/60", className)} {...props} />;
}
