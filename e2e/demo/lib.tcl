# Helpers for driving real terminals with expect.
# Each terminal is `zsh -i` in the sandbox, 34x110, with its own prompt name so we wait on it, and
# its own raw recording in $env(REC)/<name>.raw for e2e/render.
set timeout 30
log_user 0

proc term {name} {
	global spawn_id spawn_out terms
	# Keep machine-wide completion setup and its prompts out of the sandbox.
	spawn -noecho env DEMO_PROMPT=$name zsh -d -i
	stty rows 34 columns 110 < $spawn_out(slave,name)
	set terms($name) $spawn_id
	close [open "$::env(REC)/$name.raw" w]
	wait_prompt $name
	return $spawn_id
}

proc keep {name text} {
	set f [open "$::env(REC)/$name.raw" a]
	fconfigure $f -encoding utf-8 -translation lf
	puts -nonewline $f $text
	close $f
}

proc wait_prompt {name} {
	global terms
	expect {
		-i $terms($name) -re "\033\\\[6n" { keep $name $expect_out(buffer); send -i $terms($name) "\033\[1;1R"; exp_continue }
		-i $terms($name) -re "$name\[^\n\]*\[%#] " { keep $name $expect_out(buffer) }
		-i $terms($name) timeout { puts stderr "timeout waiting for the $name prompt"; exit 1 }
	}
}

# run types a command in a terminal and waits for its prompt to come back.
proc run {name cmd} {
	global terms
	send -i $terms($name) -- "$cmd\r"
	wait_prompt $name
}

# keys sends keys to a screen that stays open, then waits for a second of quiet.
proc keys {name k} {
	global terms
	send -i $terms($name) -- $k
	quiet $name
}

proc quiet {name} {
	global terms
	set timeout 1
	while {1} {
		expect {
			-i $terms($name) -re "\033\\\[6n" { keep $name $expect_out(buffer); send -i $terms($name) "\033\[1;1R"; continue }
			-i $terms($name) -re ".+" { keep $name $expect_out(buffer); continue }
			-i $terms($name) timeout { break }
		}
	}
	set timeout 30
}

proc wait_for {name re} {
	global terms
	expect {
		-i $terms($name) -re "\033\\\[6n" { keep $name $expect_out(buffer); send -i $terms($name) "\033\[1;1R"; exp_continue }
		-i $terms($name) -re $re { keep $name $expect_out(buffer) }
		-i $terms($name) timeout { puts stderr "timeout waiting for $re in $name"; exit 1 }
	}
}

proc frame {name label} { keep $name "@@FRAME $label@@\n" }
