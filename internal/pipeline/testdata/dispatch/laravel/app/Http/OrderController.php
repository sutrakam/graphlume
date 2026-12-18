<?php

namespace App\Http;

use App\Events\OrderShipped;
use App\Jobs\SendWelcome;

class OrderController
{
    public function register(int $id)
    {
        dispatch(new SendWelcome($id));
    }

    public function registerStatic(int $id)
    {
        SendWelcome::dispatch($id);
    }

    public function ship(int $id)
    {
        event(new OrderShipped($id));
    }

    public function shipStatic(int $id)
    {
        OrderShipped::dispatch($id);
    }

    public function unknown(int $id)
    {
        dispatch(new NoSuchJob($id));
    }
}
