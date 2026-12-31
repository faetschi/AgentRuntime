import { Select as SelectPrimitive } from "@base-ui/react/select";
import { CheckIcon, ChevronDownIcon } from "lucide-react";
import { cn } from "../../lib/cn";

export const Select = SelectPrimitive.Root;
export const SelectValue = SelectPrimitive.Value;

export function SelectTrigger({ className, children, ...props }: SelectPrimitive.Trigger.Props) {
	return (
		<SelectPrimitive.Trigger
			data-slot="select-trigger"
			className={cn(
				"flex h-9.5 min-w-0 select-none items-center gap-2.5 rounded-lg bg-secondary px-3 text-left transition-colors hover:bg-accent data-popup-open:bg-accent [&_svg]:size-4 [&_svg]:shrink-0",
				className as string,
			)}
			{...props}
		>
			{children}
			<SelectPrimitive.Icon className="ml-auto text-muted-foreground">
				<ChevronDownIcon />
			</SelectPrimitive.Icon>
		</SelectPrimitive.Trigger>
	);
}

export function SelectContent({ className, children, ...props }: SelectPrimitive.Popup.Props) {
	return (
		<SelectPrimitive.Portal>
			<SelectPrimitive.Positioner sideOffset={4} alignItemWithTrigger={false} className="z-50">
				<SelectPrimitive.Popup
					data-slot="select-content"
					className={cn("pop max-h-(--available-height) min-w-(--anchor-width) overflow-y-auto rounded-xl bg-popover p-1 shadow-float outline-none", className as string)}
					{...props}
				>
					<SelectPrimitive.List>{children}</SelectPrimitive.List>
				</SelectPrimitive.Popup>
			</SelectPrimitive.Positioner>
		</SelectPrimitive.Portal>
	);
}

export function SelectItem({ className, children, ...props }: SelectPrimitive.Item.Props) {
	return (
		<SelectPrimitive.Item
			data-slot="select-item"
			className={cn(
				"flex min-h-9 select-none items-center gap-2.5 rounded-lg px-2 py-1 outline-none data-highlighted:bg-accent [&_svg]:size-4 [&_svg]:shrink-0",
				className as string,
			)}
			{...props}
		>
			<SelectPrimitive.ItemText className="flex flex-1 items-center gap-2.5">{children}</SelectPrimitive.ItemText>
			<span className="size-4 text-link">
				<SelectPrimitive.ItemIndicator>
					<CheckIcon />
				</SelectPrimitive.ItemIndicator>
			</span>
		</SelectPrimitive.Item>
	);
}
