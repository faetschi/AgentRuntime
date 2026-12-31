import { TriangleAlertIcon } from "lucide-react";
import * as React from "react";
import type { Outcome } from "../lib/api";
import { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogTitle } from "./ui/alert-dialog";
import { Button } from "./ui/button";

/** One question before something that interrupts people. It stays open until the server has said yes. */
export function Ask(props: {
	open: boolean;
	onClose: () => void;
	title: string;
	text: string;
	warnings?: string[] | null;
	yes: string;
	variant?: "default" | "warn" | "destructive";
	act: (form: FormData) => Promise<Outcome>;
	children?: React.ReactNode;
}) {
	const [error, setError] = React.useState("");
	const [busy, setBusy] = React.useState(false);
	React.useEffect(() => {
		if (props.open) setError("");
	}, [props.open]);

	const submit = async (e: React.SubmitEvent<HTMLFormElement>) => {
		e.preventDefault();
		if (busy) return;
		setBusy(true);
		const { error } = await props.act(new FormData(e.currentTarget));
		setBusy(false);
		if (error) setError(error);
		else props.onClose();
	};
	return (
		<AlertDialog open={props.open} onOpenChange={(open) => open || busy || props.onClose()}>
			<AlertDialogContent>
				<form onSubmit={submit} className="grid gap-4">
					<AlertDialogTitle>{props.title}</AlertDialogTitle>
					{props.warnings?.map((w) => (
						<p key={w} className="flex gap-2 text-warn">
							<TriangleAlertIcon className="mt-0.5 size-4.5 shrink-0" />
							{w}
						</p>
					))}
					<AlertDialogDescription>{props.text}</AlertDialogDescription>
					{props.children}
					{error && (
						<p role="alert" className="text-destructive">
							{error}
						</p>
					)}
					<AlertDialogFooter>
						<AlertDialogCancel />
						<Button type="submit" variant={props.variant} aria-disabled={busy}>
							{props.yes}
						</Button>
					</AlertDialogFooter>
				</form>
			</AlertDialogContent>
		</AlertDialog>
	);
}
