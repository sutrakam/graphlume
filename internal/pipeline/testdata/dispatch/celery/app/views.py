from celery import Celery
from .tasks import send_email, long_task


def index(data):
    send_email.delay(data)


def later(data):
    send_email.apply_async(args=[data], countdown=60)


def start():
    task = long_task.apply_async()
    return task.id


def unrelated(timer):
    timer.delay(5)
