"""def fake(): pass"""
load("@rules_cc//cc:defs.bzl", "cc_library")
load(":util.bzl", "helper", short = "long_name")

DEFAULT_COPTS = ["-Wall"]
_PRIVATE = 1

ToolInfo = provider(fields = ["path"])

def _impl(ctx):
    local = helper(ctx)
    return [DefaultInfo()]

my_rule = rule(
    implementation = _impl,
    attrs = {"srcs": attr.label_list()},
)
my_aspect = aspect(implementation = _impl)
my_repo = repository_rule(implementation = _impl)
a, b = 1, 2

def wrapper(name, **kwargs):
    my_rule(name = name, **kwargs)
