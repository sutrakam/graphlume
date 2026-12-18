package db

import "testing"

// A Doctrine repository's own queries read its entity, named through the
// file's `use`; persist and remove of a variable built as or typed as the
// entity write it.
func TestORMDoctrineEntityFromAnotherFile(t *testing.T) {
	repo := `<?php

namespace App\Repository;

use App\Entity\Post;
use Doctrine\Bundle\DoctrineBundle\Repository\ServiceEntityRepository;
use Doctrine\Persistence\ManagerRegistry;

class PostRepository extends ServiceEntityRepository
{
    public function __construct(ManagerRegistry $registry)
    {
        parent::__construct($registry, Post::class);
    }

    public function findLatest(int $page = 1): array
    {
        $qb = $this->createQueryBuilder('p')
            ->where('p.publishedAt <= :now');
        return $this->findBy(['a' => 1]);
    }
}
`
	checkSummary(t, "src/Repository/PostRepository.php", repo, []string{
		"18 doctrine.createQueryBuilder READ @entity:?app\\entity\\:post certain",
		"20 doctrine.findBy READ @entity:?app\\entity\\:post certain",
	})
	ctl := `<?php

namespace App\Controller;

use App\Entity\Post;
use App\Entity\Tag;
use Doctrine\ORM\EntityManagerInterface;

class BlogController
{
    public function new(EntityManagerInterface $entityManager)
    {
        $post = new Post();
        $entityManager->persist($post);
        $tags = $entityManager->getRepository(Tag::class)->findAll();
    }

    public function delete(Post $post, EntityManagerInterface $entityManager)
    {
        $entityManager->remove($post);
        $entityManager->remove($other);
    }
}
`
	checkSummary(t, "src/Controller/BlogController.php", ctl, []string{
		"15 doctrine.findAll READ @entity:?app\\entity\\:tag certain",
		"14 doctrine.persist WRITE @entity:?app\\entity\\:post certain",
		"20 doctrine.remove WRITE @entity:?app\\entity\\:post certain",
	})
}
