from .models import Article as Post


def latest(request):
    return Post.objects.filter(title="x")


def remove(request):
    Post.objects.filter(title="x").delete()
