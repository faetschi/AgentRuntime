import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
	base: "/_agentruntime/app/",
	plugins: [react(), tailwindcss()],
	build: {
		outDir: "../../internal/edge/app/dist", // embedded by internal/edge/app.go
		emptyOutDir: true,
		assetsInlineLimit: 0, // the policy allows no data: addresses
		modulePreload: { polyfill: false },
	},
});
