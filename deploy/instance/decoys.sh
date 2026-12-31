#!/bin/sh
# When memory runs out, Linux 7.0 kills the program that is too big, and sometimes a second process milliseconds later,
# before the memory is back. That was Pi Roam's server, and the instance ended for everyone. These take its place: they do
# nothing, and with their score they are chosen before a server with less than 30% of the memory, and after a program with more.
# Raising a score needs no right. Lowering the server's would: its programs could then make themselves immune as well.
while :; do
	(
		echo 300 >/proc/self/oom_score_adj
		for _ in 1 2 3 4 5 6 7 8 9 10; do agentruntime-decoy 61 & done
	)
	agentruntime-decoy 60 # new ones only now and then: when the whole server is out of memory, they would go on for ever
done
