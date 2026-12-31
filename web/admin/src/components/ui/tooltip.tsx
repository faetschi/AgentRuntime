import { Tooltip as TooltipPrimitive } from "@base-ui/react/tooltip";
import type * as React from "react";

// Only repeats the name a control has for everyone: a tooltip never shows on a touch screen.
export function Tooltip({ text, children }: { text: string; children: React.ReactElement }) {
	return (
		<TooltipPrimitive.Root>
			<TooltipPrimitive.Trigger render={children} />
			<TooltipPrimitive.Portal>
				<TooltipPrimitive.Positioner sideOffset={6} className="z-50">
					<TooltipPrimitive.Popup data-slot="tooltip-content" className="pop rounded-md bg-foreground px-2.5 py-1 text-background text-sm">
						{text}
					</TooltipPrimitive.Popup>
				</TooltipPrimitive.Positioner>
			</TooltipPrimitive.Portal>
		</TooltipPrimitive.Root>
	);
}
