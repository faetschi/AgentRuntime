import { Meter as MeterPrimitive } from "@base-ui/react/meter";
import type * as React from "react";
import { cn } from "../../lib/cn";

// shadcn's progress, but a meter: how much of a limit is taken, not how far something has come.
export function Meter({ level, children, ...props }: MeterPrimitive.Root.Props & { level: "" | "near" | "over"; children?: React.ReactNode }) {
	return (
		<MeterPrimitive.Root data-slot="meter" {...props}>
			{children}
			<MeterPrimitive.Track className="mt-2 h-1.5 overflow-hidden rounded-full bg-track">
				<MeterPrimitive.Indicator
					className={cn("h-full transition-[width] duration-500", { "": "bg-link", near: "bg-warn", over: "bg-destructive" }[level])}
				/>
			</MeterPrimitive.Track>
		</MeterPrimitive.Root>
	);
}
