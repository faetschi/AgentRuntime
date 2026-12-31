import { Toast as ToastPrimitive } from "@base-ui/react/toast";
import { CircleAlertIcon, CircleCheckIcon, XIcon } from "lucide-react";
import { buttonVariants } from "./button";

const manager = ToastPrimitive.createToastManager();

export const toast = {
	done: (title: string) => manager.add({ title, type: "done" }),
	// Stays until it is closed, as it may say what to do.
	failed: (title: string) => manager.add({ title, type: "failed", timeout: 0, priority: "high" }),
};

export function Toaster() {
	return (
		<ToastPrimitive.Provider toastManager={manager}>
			<ToastPrimitive.Portal>
				<ToastPrimitive.Viewport className="fixed inset-x-4 bottom-4 z-60 flex flex-col gap-2 sm:left-auto sm:w-96">
					<List />
				</ToastPrimitive.Viewport>
			</ToastPrimitive.Portal>
		</ToastPrimitive.Provider>
	);
}

function List() {
	return ToastPrimitive.useToastManager().toasts.map((t) => (
		<ToastPrimitive.Root
			key={t.id}
			toast={t}
			data-slot="toast"
			className="rounded-xl bg-popover shadow-float transition-[opacity,translate] duration-200 data-ending-style:translate-y-3 data-starting-style:translate-y-3 data-ending-style:opacity-0 data-starting-style:opacity-0"
		>
			<ToastPrimitive.Content className="flex items-start gap-2.5 py-2 pr-2 pl-4">
				{t.type === "failed" ? <CircleAlertIcon className="mt-1.5 size-5 shrink-0 text-destructive" /> : <CircleCheckIcon className="mt-1.5 size-5 shrink-0 text-ok" />}
				<ToastPrimitive.Title className="flex-1 py-1.5" />
				<ToastPrimitive.Close aria-label="Close" className={buttonVariants({ variant: "ghost", size: "icon-sm" })}>
					<XIcon />
				</ToastPrimitive.Close>
			</ToastPrimitive.Content>
		</ToastPrimitive.Root>
	));
}
