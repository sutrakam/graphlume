<?php

namespace App\Billing\Jobs;

use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;

// A second job of the same class name in another namespace.
class SendWelcome implements ShouldQueue
{
    use Dispatchable;

    public function handle(): void
    {
    }
}
