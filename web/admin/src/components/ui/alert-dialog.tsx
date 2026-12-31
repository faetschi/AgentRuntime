import { AlertDialog as AlertDialogPrimitive } from "@base-ui/react/alert-dialog";
import type * as React from "react";
import { cn } from "../../lib/cn";
import { Button } from "./button";

export const AlertDialog = AlertDialogPrimitive.Root;

export function AlertDialogContent({ className, ...props }: AlertDialogPrimitive.Popup.Props) {
	return (
		<AlertDialogPrimitive.Portal>
			<AlertDialogPrimitive.Backdrop className="fixed inset-0 z-50 bg-black/40 transition-opacity duration-150 data-ending-style:opacity-0 data-starting-style:opacity-0" />
			<AlertDialogPrimitive.Popup
				data-slot="alert-dialog-content"
				className={cn(
					"-translate-x-1/2 -translate-y-1/2 pop fixed top-1/2 left-1/2 z-50 grid max-h-[calc(100dvh-2rem)] w-[calc(100vw-2rem)] max-w-md gap-4 overflow-y-auto rounded-2xl bg-popover p-6 shadow-float outline-none",
					className as string,
				)}
				{...props}
			/>
		</AlertDialogPrimitive.Portal>
	);
}

export function AlertDialogTitle({ className, ...props }: AlertDialogPrimitive.Title.Props) {
	return <AlertDialogPrimitive.Title data-slot="alert-dialog-title" className={cn("font-heading font-semibold text-xl", className as string)} {...props} />;
}

export function AlertDialogDescription({ className, ...props }: AlertDialogPrimitive.Description.Props) {
	return <AlertDialogPrimitive.Description data-slot="alert-dialog-description" className={cn("text-muted-foreground", className as string)} {...props} />;
}

export function AlertDialogFooter({ className, ...props }: React.ComponentProps<"div">) {
	return <div data-slot="alert-dialog-footer" className={cn("mt-2 flex justify-end gap-2", className)} {...props} />;
}

export function AlertDialogCancel({ children = "Cancel" }: { children?: React.ReactNode }) {
	return <AlertDialogPrimitive.Close render={<Button variant="secondary" />}>{children}</AlertDialogPrimitive.Close>;
}
