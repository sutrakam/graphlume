<?php

namespace App\Http\Controllers;

use App\Tag;
use App\Article;
use Illuminate\Support\Facades\Cache;

class TagController
{
    public function index()
    {
        return Tag::all();
    }

    public function store()
    {
        return Article::create(['title' => 'x']);
    }

    public function cached()
    {
        return Cache::get('tags');
    }
}
