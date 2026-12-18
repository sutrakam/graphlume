<?php

namespace App\Controller\Admin;

use Symfony\Component\Routing\Attribute\Route;

#[Route('/admin/post')]
final class BlogController extends AbstractController
{
    #[Route('/', name: 'admin_index', methods: ['GET'])]
    public function index(): Response
    {
    }

    #[Route('/{id:post}/edit', name: 'admin_post_edit', requirements: ['id' => Requirement::POSITIVE_INT], methods: ['GET', 'POST'])]
    public function edit(Request $request, Post $post): Response
    {
    }

    #[Route('/page/{page<\d+>?1}', name: 'admin_page', methods: ['GET'])]
    public function page(int $page): Response
    {
    }
}
