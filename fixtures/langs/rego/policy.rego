package shop.authz

import data.shop.roles
import rego.v1

default allow := false

max_items := 5

limits := {"free": 1, "paid": max_items}

allow if {
	is_admin(input.user)
}

allow if {
	input.user.id == input.order.owner
}

is_admin(user) if {
	user.role == "admin"
}

double(x) := y if {
	y := x * 2
}

deny contains msg if {
	double(count(input.items)) > max_items
	msg := "too many items"
}

ports[name] := port if {
	some name, port in input.ports
}

default locked := true

test_allow_admin if {
	allow with input as {"user": {"role": "admin"}}
}
