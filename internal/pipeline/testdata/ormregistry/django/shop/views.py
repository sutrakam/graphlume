from shop.models import Article


def stock(request):
    return Article.objects.all()
