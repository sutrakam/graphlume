<?php

namespace App\Controller;

use App\Entity\Post;
use Doctrine\ORM\EntityManagerInterface;

class BlogController
{
    public function create(EntityManagerInterface $entityManager): void
    {
        $post = new Post();
        $entityManager->persist($post);
        $entityManager->flush();
    }
}
