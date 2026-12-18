<?php

use App\Http\Controllers\PhotoController;

Route::group(['namespace' => 'Api'], function () {
    Route::get('tags', 'TagController@index');

    Route::resource('articles', 'ArticleController', [
        'except' => [
            'create', 'edit'
        ]
    ]);

    Route::resource('articles/{article}/comments', 'CommentController', [
        'only' => [
            'index', 'store', 'destroy'
        ]
    ]);

    Route::resource('photos', PhotoController::class)->only(['index', 'show']);

    Route::apiResource('users', 'Admin\UserController', ['parameters' => ['users' => 'member']]);

    Route::resource('drafts', 'DraftController', $draftOptions);

    Route::resource('notes', 'NoteController')->except($hidden);
});
