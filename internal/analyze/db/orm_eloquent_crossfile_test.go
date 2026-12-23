package db

import "testing"

// An Eloquent model a controller imports is queried there through its static
// calls, named through the `use` (an alias to the class's own name); a facade
// (`Route::get`) is not the application's and is not.
func TestORMEloquentModelImportedFromAnotherFile(t *testing.T) {
	src := `<?php

namespace App\Http\Controllers\Api;

use App\Tag;
use App\Models\Article as Post;
use Illuminate\Support\Facades\Route;

class TagController extends ApiController
{
    public function index()
    {
        $tags = Tag::all()->pluck('name');
        Post::where('slug', $slug)->firstOrFail();
        Post::create($data);
        Route::get('x', 'y');
        $this->em->getRepository(Tag::class)->find(1);
        return $tags;
    }
}
`
	// Line 17, Tag::class, names the class: no query on it.
	checkSummary(t, "app/Http/Controllers/Api/TagController.php", src, []string{
		"13 eloquent.all READ @entity:?app\\:tag certain",
		"14 eloquent.where READ @entity:?app\\models\\:article certain",
		"15 eloquent.create WRITE @entity:?app\\models\\:article certain",
	})
}
