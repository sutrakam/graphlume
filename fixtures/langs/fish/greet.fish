#!/usr/bin/env fish
# A function is a definition; variables, aliases and calls are not.
set -g GREETING hello

function greet --description 'Say hello' --argument-names name
    set -l text "$GREETING $name"
    echo $text
end

function __greet_helper -a a b; echo $a $b; end

if status is-interactive
    function greet_loudly --wraps=greet
        greet $argv | string upper
    end
end

function outer
    function inner
        echo in
    end
    inner; and greet_loudly (__greet_helper 1 2)
end

alias g greet
abbr -a gl greet_loudly

function on_exit --on-event fish_exit
    outer
end

greet world
