import { Button as ButtonPrimitive } from "@base-ui/react/button";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "../../lib/cn";

export const buttonVariants = cva(
	"inline-flex shrink-0 select-none items-center justify-center gap-2 whitespace-nowrap rounded-lg font-semibold transition-[background-color,scale] active:scale-[.98] disabled:pointer-events-none disabled:opacity-50 aria-disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:size-4.5 [&_svg]:shrink-0",
	{
		variants: {
			variant: {
				default: "bg-primary text-primary-foreground hover:bg-primary/85",
				outline: "bg-card hover:bg-accent aria-expanded:bg-accent",
				secondary: "bg-secondary hover:bg-accent aria-expanded:bg-accent",
				ghost: "text-muted-foreground hover:bg-accent hover:text-foreground aria-expanded:bg-accent",
				warn: "bg-[color-mix(in_srgb,var(--warn)_14%,var(--card))] text-warn hover:bg-[color-mix(in_srgb,var(--warn)_22%,var(--card))]",
				destructive: "bg-[#a8261c] text-white hover:bg-[#8f2018]",
				"destructive-ghost": "text-destructive hover:bg-destructive/10",
			},
			size: { default: "h-9.5 px-4", icon: "size-9.5", "icon-sm": "size-8 rounded-md" },
		},
		defaultVariants: { variant: "default", size: "default" },
	},
);

export function Button({ className, variant, size, ...props }: ButtonPrimitive.Props & VariantProps<typeof buttonVariants>) {
	return <ButtonPrimitive data-slot="button" className={cn(buttonVariants({ variant, size }), className as string)} {...props} />;
}
