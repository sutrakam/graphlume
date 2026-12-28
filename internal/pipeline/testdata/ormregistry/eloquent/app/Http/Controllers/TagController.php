<?php

namespace App\Http\Controllers;

use App\Tag;
use App\Article;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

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

    public function joined()
    {
        return DB::table('articles')
            ->join('tags', 'tags.id', '=', 'articles.tag_id')
            ->get();
    }

    public function cached()
    {
        return Cache::get('tags');
    }
}
