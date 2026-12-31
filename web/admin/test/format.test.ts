import assert from "node:assert/strict";
import { test } from "node:test";
import { ago, clock, period, resetDay, short } from "../src/lib/format.ts";

test("times", () => {
	const now = new Date(2026, 11, 31, 12, 0);
	const at = (...d: [number, number, number, number, number]) => new Date(...d).toISOString();
	assert.equal(clock(at(2026, 11, 31, 8, 12), now), "08:12");
	assert.equal(clock(at(2026, 11, 30, 18, 2), now), "yesterday 18:02");
	assert.equal(clock(at(2026, 11, 29, 16, 20), now), "29 Dec 16:20");
	assert.equal(ago(at(2026, 11, 31, 12, 1), now), "just now"); // the server's clock may be ahead
	assert.equal(ago(at(2026, 11, 31, 11, 56), now), "4 min ago");
	assert.equal(resetDay("2027-01-01T00:00:00Z"), "1 Jan"); // in every time zone
});

test("amounts", () => {
	assert.deepEqual(short("1.6 GB", "4.0 GB"), ["1.6", "4 GB"]);
	assert.deepEqual(short("unknown", "10.0 GB"), ["unknown", "10 GB"]);
	assert.deepEqual(short("3.1 GB", ""), ["3.1 GB", ""]);
	assert.equal(period("7d"), "Every 7d");
});
