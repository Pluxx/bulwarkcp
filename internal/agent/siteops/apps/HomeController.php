<?php

namespace App\Controller;

use Symfony\Component\HttpFoundation\Response;
use Symfony\Component\Routing\Attribute\Route;

/** The first page, so that the new site answers. Replace it with your own. */
final class HomeController
{
    #[Route('/', name: 'home')]
    public function __invoke(): Response
    {
        return new Response('<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>Symfony</title></head><body><h1>Symfony is running</h1><p>Edit src/Controller/HomeController.php to replace this page.</p></body></html>');
    }
}
