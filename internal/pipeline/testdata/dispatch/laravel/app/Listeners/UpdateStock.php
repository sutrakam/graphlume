<?php

namespace App\Listeners;

use App\Events\OrderShipped;

class UpdateStock
{
    public function handle(OrderShipped $event): void
    {
    }
}
