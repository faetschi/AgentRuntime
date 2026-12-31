import { Combobox as ComboboxPrimitive } from "@base-ui/react/combobox";
import { SearchIcon, XIcon } from "lucide-react";
import { cn } from "../../lib/cn";
import { buttonVariants } from "./button";

export const Combobox = ComboboxPrimitive.Root;
export const ComboboxList = ComboboxPrimitive.List;

export function ComboboxInput({ className, ...props }: ComboboxPrimitive.Input.Props) {
	return (
		<ComboboxPrimitive.InputGroup
			data-slot="combobox-input"
			className={cn(
				"flex h-9.5 min-w-0 items-center gap-2.5 rounded-lg border border-input pr-1 pl-3 focus-within:outline-2 focus-within:outline-ring focus-within:outline-offset-1",
				className as string,
			)}
		>
			<SearchIcon className="size-4 shrink-0 text-muted-foreground" />
			<ComboboxPrimitive.Input className="h-full min-w-0 flex-1 outline-none placeholder:text-muted-foreground" {...props} />
			<ComboboxPrimitive.Clear aria-label="Clear" className={buttonVariants({ variant: "ghost", size: "icon-sm" })}>
				<XIcon />
			</ComboboxPrimitive.Clear>
		</ComboboxPrimitive.InputGroup>
	);
}

export function ComboboxContent({ className, ...props }: ComboboxPrimitive.Popup.Props) {
	return (
		<ComboboxPrimitive.Portal>
			<ComboboxPrimitive.Positioner sideOffset={4} align="start" className="z-50">
				<ComboboxPrimitive.Popup
					data-slot="combobox-content"
					className={cn(
						"pop max-h-[min(20rem,var(--available-height))] w-(--anchor-width) overflow-y-auto rounded-xl bg-popover p-1 shadow-float outline-none",
						className as string,
					)}
					{...props}
				/>
			</ComboboxPrimitive.Positioner>
		</ComboboxPrimitive.Portal>
	);
}

export function ComboboxItem({ className, ...props }: ComboboxPrimitive.Item.Props) {
	return (
		<ComboboxPrimitive.Item
			data-slot="combobox-item"
			className={cn("flex select-none items-center gap-2.5 rounded-lg px-2 py-1.5 outline-none data-highlighted:bg-accent [&_svg]:size-4", className as string)}
			{...props}
		/>
	);
}

export function ComboboxEmpty({ className, ...props }: ComboboxPrimitive.Empty.Props) {
	return <ComboboxPrimitive.Empty data-slot="combobox-empty" className={cn("px-2 py-3 text-muted-foreground empty:hidden", className as string)} {...props} />;
}
