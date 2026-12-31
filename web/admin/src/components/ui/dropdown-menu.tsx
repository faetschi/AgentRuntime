import { Menu as MenuPrimitive } from "@base-ui/react/menu";
import { cn } from "../../lib/cn";

export const DropdownMenu = MenuPrimitive.Root;
export const DropdownMenuTrigger = MenuPrimitive.Trigger;

export function DropdownMenuContent({ className, ...props }: MenuPrimitive.Popup.Props) {
	return (
		<MenuPrimitive.Portal>
			<MenuPrimitive.Positioner sideOffset={4} align="end" className="z-50">
				<MenuPrimitive.Popup
					data-slot="dropdown-menu-content"
					className={cn("pop min-w-48 rounded-xl bg-popover p-1 shadow-float outline-none", className as string)}
					{...props}
				/>
			</MenuPrimitive.Positioner>
		</MenuPrimitive.Portal>
	);
}

const item = "flex min-h-9 select-none items-center gap-2.5 rounded-lg px-2 outline-none data-highlighted:bg-accent [&_svg]:size-4 [&_svg]:text-muted-foreground";

export function DropdownMenuItem({ className, ...props }: MenuPrimitive.Item.Props) {
	return <MenuPrimitive.Item data-slot="dropdown-menu-item" className={cn(item, className as string)} {...props} />;
}

export function DropdownMenuLink({ className, ...props }: MenuPrimitive.LinkItem.Props) {
	return <MenuPrimitive.LinkItem data-slot="dropdown-menu-item" className={cn(item, className as string)} {...props} />;
}
