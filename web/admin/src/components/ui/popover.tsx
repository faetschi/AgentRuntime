import { Popover as PopoverPrimitive } from "@base-ui/react/popover";
import { cn } from "../../lib/cn";

export const Popover = PopoverPrimitive.Root;
export const PopoverTrigger = PopoverPrimitive.Trigger;

export function PopoverContent({ className, ...props }: PopoverPrimitive.Popup.Props) {
	return (
		<PopoverPrimitive.Portal>
			<PopoverPrimitive.Positioner sideOffset={4} align="end" collisionPadding={12} className="z-50">
				<PopoverPrimitive.Popup
					data-slot="popover-content"
					className={cn("pop w-72 max-w-(--available-width) rounded-xl bg-popover p-3.5 text-sm shadow-float outline-none", className as string)}
					{...props}
				/>
			</PopoverPrimitive.Positioner>
		</PopoverPrimitive.Portal>
	);
}
