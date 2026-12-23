<?php

namespace App\Entity;

use Doctrine\ORM\Mapping as ORM;

#[ORM\Entity(repositoryClass: OrderRepository::class)]
#[ORM\Table(name: 'shop_orders')]
class Order
{
    #[ORM\Id]
    #[ORM\Column]
    private int $id;
}

#[ORM\Entity]
class OrderLine
{
}

/**
 * @ORM\Entity
 * @ORM\Table(name="invoices")
 */
class Invoice
{
}

class OrderService
{
    public function load($em, int $id)
    {
        return $em->getRepository(Order::class)->find($id);
    }

    public function lines($em)
    {
        return $em->getRepository(OrderLine::class)->findBy(['open' => true]);
    }
}
