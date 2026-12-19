from celery import Celery

celery = Celery("app")


@celery.task
def send_email(data):
    return data


@celery.task(bind=True)
def long_task(self):
    return 1
