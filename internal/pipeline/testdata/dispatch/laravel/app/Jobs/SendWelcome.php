<?php

namespace App\Jobs;

use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;

class SendWelcome implements ShouldQueue
{
    use Dispatchable, Queueable;

    public function __construct(public int $userId)
    {
    }

    public function handle(Mailer $mailer): void
    {
        $mailer->welcome($this->userId);
    }
}
