import { CSPProvider } from "@base-ui/react/csp-provider";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { Toaster } from "./components/ui/toast";
import { InstancePage } from "./pages/instance";
import "./index.css";

// The server decides which address gets this script. So far that is one page: /admin/instances/<id>.
const id = decodeURIComponent(location.pathname.split("/")[3]);

createRoot(document.getElementById("root")!).render(
	<StrictMode>
		{/* The page's policy allows no style tags, so the components must not try. */}
		<CSPProvider disableStyleElements>
			<InstancePage id={id} />
			<Toaster />
		</CSPProvider>
	</StrictMode>,
);
