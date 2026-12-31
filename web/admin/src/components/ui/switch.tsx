import { Switch as SwitchPrimitive } from "@base-ui/react/switch";
import { cn } from "../../lib/cn";

export function Switch({ className, ...props }: SwitchPrimitive.Root.Props) {
	return (
		<SwitchPrimitive.Root
			data-slot="switch"
			className={cn(
				"relative inline-flex h-5.5 w-10 shrink-0 cursor-pointer items-center rounded-full border-2 border-input transition-colors after:absolute after:-inset-2 data-checked:border-primary data-checked:bg-primary",
				className as string,
			)}
			{...props}
		>
			<SwitchPrimitive.Thumb className="block size-3.5 translate-x-0.5 rounded-full bg-input transition-[translate,background-color] data-checked:translate-x-5 data-checked:bg-white" />
		</SwitchPrimitive.Root>
	);
}
