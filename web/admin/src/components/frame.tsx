import { BoxIcon, CircleHelpIcon, Grid2x2Icon, KeyRoundIcon, LayoutDashboardIcon, LogOutIcon, ScrollTextIcon, UsersIcon } from "lucide-react";
import type * as React from "react";
import { cn } from "../lib/cn";
import { Skeleton } from "./ui/skeleton";

const sections = [
	{ href: "/admin", text: "Overview", icon: LayoutDashboardIcon },
	{ href: "/admin/people", text: "People", icon: UsersIcon },
	{ href: "/admin/instances", text: "Instances", icon: BoxIcon },
	{ href: "/admin/keys", text: "AI keys", icon: KeyRoundIcon },
	{ href: "/admin/audit", text: "Audit log", icon: ScrollTextIcon },
];

const mine =
	"flex size-9.5 cursor-pointer items-center justify-center gap-3 rounded-lg text-sm hover:bg-sidebar-accent md:h-8.5 md:w-full md:justify-start md:px-3 [&_svg]:size-4.5 [&_svg]:shrink-0";
const label = "max-md:sr-only";

/** The side bar, on a narrow screen a bar at the top, and the page in it. */
export function Frame({ section, me, children }: { section: string; me?: string; children: React.ReactNode }) {
	return (
		<div className="md:grid md:min-h-dvh md:grid-cols-[13.5rem_minmax(0,1fr)]">
			<a href="#content" className="sr-only z-50 rounded-lg bg-card px-4 py-2 focus:not-sr-only focus:fixed focus:top-2 focus:left-2">
				Skip to the content
			</a>
			<header className="flex flex-wrap items-center bg-sidebar px-3.5 pt-2 pb-1.5 text-white md:sticky md:top-0 md:h-dvh md:flex-col md:flex-nowrap md:items-stretch md:overflow-y-auto md:py-6 [&_:focus-visible]:outline-white">
				<a href="/admin" className="flex items-center gap-2.5 rounded-lg font-heading font-semibold text-[1.1875rem] md:mb-6 md:px-3">
					<svg viewBox="0 0 22 22" aria-hidden="true" className="size-6 fill-none stroke-[1.5] stroke-white/80">
						<rect x="1" y="1" width="20" height="20" rx="4" />
						<g className="fill-[#4cc57f] stroke-none">
							<circle cx="7" cy="7" r="2.6" />
							<circle cx="15" cy="7" r="2.6" />
							<circle cx="7" cy="15" r="2.6" />
						</g>
						<circle cx="15" cy="15" r="2.2" />
					</svg>
					AgentRuntime
				</a>
				<nav aria-label="Admin" className="order-last mt-1.5 grid w-full grid-cols-5 gap-1 md:order-none md:mt-0 md:block md:space-y-1">
					{sections.map(({ href, text, icon: Icon }) => (
						<a
							key={href}
							href={href}
							aria-current={section === text ? "page" : undefined}
							className={cn(
								"flex flex-col items-center gap-1 rounded-lg py-1.5 text-white/90 text-xs transition-colors hover:bg-sidebar-accent/60 md:h-9.5 md:flex-row md:gap-3 md:px-3 md:text-base",
								section === text && "bg-sidebar-accent font-semibold text-white hover:bg-sidebar-accent",
							)}
						>
							<Icon className="size-4.5" />
							{text}
						</a>
					))}
				</nav>
				<div className="ml-auto flex md:mt-auto md:ml-0 md:block md:pt-6">
					<div className="hidden px-3 pb-1.5 font-semibold text-sm md:block">{me ?? <Skeleton className="h-5 w-24 bg-white/20" />}</div>
					<a href="/" title="My instances" className={mine}>
						<Grid2x2Icon />
						<span className={label}>My instances</span>
					</a>
					<a href="/admin#words" title="Help" className={mine}>
						<CircleHelpIcon />
						<span className={label}>Help</span>
					</a>
					<form method="post" action="/logout">
						<button type="submit" title="Log out" className={mine}>
							<LogOutIcon />
							<span className={label}>Log out</span>
						</button>
					</form>
				</div>
			</header>
			<main id="content" className="mx-auto w-full max-w-[76.5rem] px-3.5 pt-5 pb-12 sm:px-6 md:px-12 md:pt-10">
				{children}
			</main>
		</div>
	);
}
