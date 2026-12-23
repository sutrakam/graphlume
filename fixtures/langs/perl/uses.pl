use strict;
use List::Util qw(sum);

sub total {
    return sum(@_);
}

sub report {
    print total(1, 2), "\n";
}
