import json
import logging
from os import environ

from lib.handlers.directory.collector import Collector
from lib.envparse import rmq_uri
from lib.rmq.rmq_consumer import RMQConsumer

logging.basicConfig(level=environ.get('RMQ2FILE_LOGLEVEL', 'INFO').upper())
logger = logging.getLogger(__name__)


class MyCollector(Collector):
    """
    Override DATADIR to use our envvar.
    """
    DATADIR = environ.get(
        'RMQ2FILE_COLLECTOR_PATH', '/srv/gocollect-data')


def callback(ch, method, properties, body):
    try:
        if isinstance(body, bytes):
            body = body.decode('utf-8')
        json_body = json.loads(body)

        regid = json_body.get('regid')
        if regid is None:
            logger.error('No regid found!!! %s', body)
            return

        # Collect stuff to directory structure.
        collector = MyCollector(
            regid,
            json_body.get('collectkey'),
            json_body.get('seenip'),
            json.dumps(json_body.get('data', {})))
        collector.collect()

    except Exception:  # Never crash
        logger.exception('Problem!')


def main():
    # rmq[s]://HOST[:PORT]/VIRTUAL_HOST/EXCHANGE[/QUEUE]
    uri = rmq_uri(environ.get('RMQ2FILE_QUEUE_URI', ''))

    parameters = uri.connection_parameters(heartbeat=10)

    # Reconnect if we have not received anything for this many seconds
    # (0 to disable). All clients push every 4 hours, so with any
    # reasonable amount of clients, we should get messages constantly.
    idle_timeout = int(environ.get('RMQ2FILE_IDLE_TIMEOUT', '1800'))

    consumer = RMQConsumer(
        parameters, callback, uri.exchange, uri.routing_key, uri.queue,
        idle_timeout=idle_timeout)

    try:
        logger.info('Started')
        consumer.run()
    except (KeyboardInterrupt, SystemExit):
        consumer.stop()
        logger.info('Exited')
